//go:build linux

package backhaul

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wantasticmesh/internal/iproute"
)

func TestLinuxParentForwardVerifierUsesRetainedSourceAndFailsClosed(t *testing.T) {
	v, err := NewLinuxParentForwardVerifier("192.0.2.10", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "args")
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> '"+log+"'\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	v.pingBinary = probe
	route := filepath.Join(t.TempDir(), "ip")
	if err := os.WriteFile(route, []byte("#!/bin/sh\necho '192.0.2.1 via 192.0.2.254 dev mesh0 src 192.0.2.10'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	v.routeBinary = route
	if err := v.Verify(context.Background(), "mesh0", oldParent); err != nil {
		t.Fatal(err)
	}
	v.BridgeMaster = "br-lan"
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil ||
		!strings.Contains(err.Error(), "root route does not use parent") {
		t.Fatalf("bridged path accepted without wireless-port proof: %v", err)
	}
	v.BridgeMaster = ""
	args, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(args); got != strings.Repeat("-I\n192.0.2.10\n-c\n1\n-W\n1\n192.0.2.1\n", 2) {
		t.Fatalf("probe args: %q", got)
	}
	once := filepath.Join(t.TempDir(), "first")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\n[ ! -e '"+once+"' ] || exit 1\ntouch '"+once+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil {
		t.Fatal("one reply incorrectly qualified forwarding")
	}
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil || !strings.Contains(err.Error(), "source-bound forwarding probe") {
		t.Fatalf("failed forwarding accepted: %v", err)
	}
	if err := os.WriteFile(route, []byte("#!/bin/sh\necho '192.0.2.1 via 192.0.2.254 dev eth0 src 192.0.2.10'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil || !strings.Contains(err.Error(), "root route does not use parent") {
		t.Fatalf("wired route accepted: %v", err)
	}
	if _, err := NewLinuxParentForwardVerifier("0.0.0.0", "192.0.2.1"); err == nil {
		t.Fatal("unspecified source accepted")
	}
}

func TestRouteUsesParentAcceptsObservedQSDKFromButRejectsAmbiguity(t *testing.T) {
	const direct = "10.98.98.1 from 10.98.98.2 dev wmbhsta0 uid 0\n    cache\n"
	for _, tt := range []struct {
		name, route string
		want        bool
	}{
		{"observed QSDK direct", direct, true},
		{"explicit src", "10.98.98.1 dev wmbhsta0 src 10.98.98.2\n", true},
		{"matching from and src", "10.98.98.1 from 10.98.98.2 dev wmbhsta0 src 10.98.98.2\n", true},
		{"conflicting from and src", "10.98.98.1 from 10.98.98.2 dev wmbhsta0 src 10.98.98.3\n", false},
		{"duplicate from", "10.98.98.1 from 10.98.98.2 from 10.98.98.2 dev wmbhsta0\n", false},
		{"wrong source", "10.98.98.1 from 10.98.98.3 dev wmbhsta0\n", false},
		{"wrong destination", "10.98.98.9 from 10.98.98.2 dev wmbhsta0\n", false},
		{"wrong device", "10.98.98.1 from 10.98.98.2 dev br-lan\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := iproute.MatchesLookup(tt.route, "wmbhsta0", "10.98.98.2", "10.98.98.1"); got != tt.want {
				t.Fatalf("route accepted=%v, want %v: %q", got, tt.want, tt.route)
			}
		})
	}
}

// The bridge lab supplies a real peer namespace serving the measurement endpoint.
// The association readback is fixed so this test qualifies only the L3/L2 path.
func TestParentBridgePortWithKernel(t *testing.T) {
	if os.Getenv("CAMESHD_PARENT_BRIDGE_LAB") != "1" {
		t.Skip("requires disposable bridge fixture")
	}
	source, dest := "192.0.2.2", "192.0.2.1"
	v, err := NewLinuxParentForwardVerifier(source, dest)
	if err != nil {
		t.Fatal(err)
	}
	v.BridgeMaster = "brtest"
	for _, port := range []string{"airtest", "wiretest"} {
		good := port == "airtest"
		if err := v.Verify(context.Background(), port, oldParent); (err == nil) != good {
			t.Fatalf("ICMP on %s: %v", port, err)
		}
		s, err := NewLinuxParentServiceSampler(source, dest, port, 8191, "/probe.bin", MinParentSampleBytes,
			func(context.Context) (ParentAssociation, error) { return oldParent, nil })
		if err != nil {
			t.Fatal(err)
		}
		result, err := s.Sample(context.Background(), oldParent)
		if (err == nil) != good || good && !validServiceSample(result) {
			t.Fatalf("TCP on %s: %+v %v", port, result, err)
		}
	}
}
