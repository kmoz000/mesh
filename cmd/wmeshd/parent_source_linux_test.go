//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestParentSourceDiscoveryOwnsKernelRoute(t *testing.T) {
	const root, source, station = "10.77.0.1", "10.77.0.3", "wmbhsta0"
	for _, tc := range []struct {
		name, routeDev, master, address, fdb string
		stationOK, want                      bool
	}{
		{"direct station", station, "", source, "", true, true},
		{"station replaced during lookup", station, "", source, "", true, false},
		{"station bridged during lookup", station, "", source, "", true, false},
		{"bridge only on station", "br-lan", "br-lan", source, "02:01:02:03:04:05 dev wmbhsta0 master br-lan", true, true},
		{"management route", "eth0", "", source, "", true, false},
		{"overlay route", "wg0", "", source, "", true, false},
		{"bridge on ethernet", "br-lan", "br-lan", source, "02:01:02:03:04:05 dev eth0 master br-lan", true, false},
		{"bridge ambiguous ports", "br-lan", "br-lan", source, "02:01:02:03:04:05 dev wmbhsta0 master br-lan\n02:01:02:03:04:05 dev eth0 master br-lan", true, false},
		{"source missing from owned path", station, "", "10.77.0.4", "", true, false},
		{"not a managed station", station, "", source, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stationReads, masterReads := 0, 0
			p := parentSourceProbe{
				station: func(name string) (int, error) {
					stationReads++
					if tc.name == "station replaced during lookup" && stationReads > 1 {
						return 10, nil
					}
					if name == station && tc.stationOK {
						return 9, nil
					}
					return 0, errors.New("not a managed station")
				},
				master: func(name string) (string, error) {
					masterReads++
					if tc.name == "station bridged during lookup" && masterReads > 1 {
						return "br-new", nil
					}
					return tc.master, nil
				},
				run: func(_ context.Context, cmd string, args ...string) ([]byte, error) {
					if cmd == "bridge" {
						return []byte(tc.fdb), nil
					}
					if cmd != "ip" {
						return nil, fmt.Errorf("foreign command %s", cmd)
					}
					line := strings.Join(args, " ")
					switch {
					case strings.HasPrefix(line, "-4 route get "+root):
						return []byte(root + " dev " + tc.routeDev + " src " + source + " uid 0"), nil
					case strings.HasPrefix(line, "-4 -o addr show dev "):
						return []byte("9: " + tc.routeDev + " inet " + tc.address + "/24 scope global " + tc.routeDev), nil
					case strings.HasPrefix(line, "-4 neigh show to "):
						return []byte(root + " lladdr 02:01:02:03:04:05 REACHABLE"), nil
					}
					return nil, fmt.Errorf("unrecognized ip command %s", line)
				},
			}
			got, err := discoverParentSource(context.Background(), root, station, p)
			if (err == nil) != tc.want || (tc.want && got != source) {
				t.Fatalf("source=%q err=%v want=%v", got, err, tc.want)
			}
		})
	}
}

// Exercise the kernel-selected source in disposable namespaces. The station
// type check is injected here; the unit test above covers its fail-closed gate.
func TestParentSourceKernelNetNS(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("network namespaces require root")
	}
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("iproute2 is unavailable")
	}
	suffix := fmt.Sprintf("%05x", time.Now().UnixNano()&0xfffff)
	clientNS, rootNS := "cpsc"+suffix, "cpsr"+suffix
	station, peer := "ps"+suffix, "pr"+suffix
	management, managementPeer := "pm"+suffix, "pn"+suffix
	run := func(args ...string) ([]byte, error) { return exec.Command("ip", args...).CombinedOutput() }
	if out, err := run("netns", "add", clientNS); err != nil {
		t.Skipf("netns unavailable: %v %s", err, out)
	}
	defer run("netns", "del", clientNS)
	if out, err := run("netns", "add", rootNS); err != nil {
		t.Fatalf("second namespace: %v %s", err, out)
	}
	defer run("netns", "del", rootNS)
	steps := [][]string{
		{"link", "add", station, "type", "veth", "peer", "name", peer},
		{"link", "set", station, "netns", clientNS}, {"link", "set", peer, "netns", rootNS},
		{"-n", clientNS, "addr", "add", "198.18.77.2/30", "dev", station},
		{"-n", rootNS, "addr", "add", "198.18.77.1/30", "dev", peer},
		{"-n", clientNS, "link", "set", station, "up"},
		{"-n", rootNS, "link", "set", peer, "up"},
	}
	for _, step := range steps {
		if out, err := run(step...); err != nil {
			t.Fatalf("ip %v: %v %s", step, err, out)
		}
	}
	p := parentSourceProbe{
		station: func(name string) (int, error) {
			if name == station {
				return 9, nil
			}
			return 0, errors.New("wrong station")
		},
		master: func(string) (string, error) { return "", nil },
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, "ip", append([]string{"netns", "exec", clientNS, name}, args...)...).CombinedOutput()
		},
	}
	if source, err := discoverParentSource(context.Background(), "198.18.77.1", station, p); err != nil || source != "198.18.77.2" {
		t.Fatalf("kernel station source=%s err=%v", source, err)
	}
	steps = [][]string{
		{"link", "add", management, "type", "veth", "peer", "name", managementPeer},
		{"link", "set", management, "netns", clientNS}, {"link", "set", managementPeer, "netns", rootNS},
		{"-n", clientNS, "addr", "add", "198.18.78.2/30", "dev", management},
		{"-n", rootNS, "addr", "add", "198.18.78.1/30", "dev", managementPeer},
		{"-n", clientNS, "link", "set", management, "up"},
		{"-n", rootNS, "link", "set", managementPeer, "up"},
		{"-n", clientNS, "route", "add", "198.18.77.1/32", "dev", management, "src", "198.18.78.2"},
	}
	for _, step := range steps {
		if out, err := run(step...); err != nil {
			t.Fatalf("ip %v: %v %s", step, err, out)
		}
	}
	if source, err := discoverParentSource(context.Background(), "198.18.77.1", station, p); err == nil {
		t.Fatalf("management route accepted as station source %q", source)
	}
}

func TestParentRouteSourceRejectsAmbiguity(t *testing.T) {
	for _, row := range []string{
		"10.77.0.1 dev eth0 src 10.77.0.3 dev wmbhsta0",
		"10.77.0.1 dev wmbhsta0 src 10.77.0.3 src 10.77.0.4",
		"10.77.0.1 dev wmbhsta0 uid 0",
		"10.77.0.1 dev wmbhsta0 src 10.77.0.3\nother route",
		"10.77.0.2 dev wmbhsta0 src 10.77.0.3",
	} {
		if src, dev, err := parentRouteSource(row, "10.77.0.1"); err == nil {
			t.Fatalf("ambiguous route accepted: %q %q: %q", src, dev, row)
		}
	}
}
