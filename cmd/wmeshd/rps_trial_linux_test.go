package main

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRPSTrialOnlyReleasesOwnedQueueMasks(t *testing.T) {
	var files []*os.File
	for _, mask := range []string{"b", "c", "b", "0"} {
		f, err := os.CreateTemp(t.TempDir(), "rps_cpus")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(mask + "\n"); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	lease := rpsLease{Mask: "0000000b"}
	if err := lease.restore(files, []bool{true, true, false, true}); err == nil {
		t.Fatal("foreign mask not reported")
	}
	for i, want := range []string{"0", "c", "b", "0"} {
		if got, err := queueMask(files[i]); got != want || err != nil {
			t.Fatal(i, got, err)
		}
	}
}
func TestRPSTrialLatencyWindow(t *testing.T) {
	var w rpsLatencyWindow
	for i, ms := range []int{15, 3, 4, 3, 3, 4, 20, 4, 21} {
		if got := w.exceeds(time.Duration(ms)*time.Millisecond, 10*time.Millisecond); got != (i == 8) {
			t.Fatal(i, got)
		}
	}
}

func TestRPSProbeDiscoversWirelessServicePath(t *testing.T) {
	const port = "wlan0"
	dst := netip.MustParseAddrPort("192.0.2.10:8080")
	for _, tc := range []struct {
		name, device, master, configuredDev, address string
		ok                                           bool
	}{
		{"station", port, "", "", "192.0.2.2", true},
		{"bridged AP", "br-mesh", "br-mesh", "", "192.0.2.2", true},
		{"explicit matching bridge", "br-mesh", "br-mesh", "br-mesh", "192.0.2.2", true},
		{"unrelated management", "eth0", "", "", "192.0.2.2", false},
		{"bridge mismatch", "br-lan", "br-mesh", "", "192.0.2.2", false},
		{"explicit mismatch", "br-mesh", "br-mesh", "eth0", "192.0.2.2", false},
		{"address moved", port, "", "", "192.0.2.5", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := parentSourceProbe{
				master: func(string) (string, error) { return tc.master, nil },
				run: func(_ context.Context, name string, args ...string) ([]byte, error) {
					switch strings.Join(args, " ") {
					case "-4 route get 192.0.2.10":
						return []byte("192.0.2.10 dev " + tc.device + " src 192.0.2.2"), nil
					case "-4 -o addr show dev " + tc.device:
						return []byte("7: " + tc.device + " inet " + tc.address + "/24 scope global " + tc.device), nil
					}
					return nil, fmt.Errorf("unexpected command %s %v", name, args)
				},
			}
			got, err := resolveRPSProbe(context.Background(), port, "", tc.configuredDev, dst, path)
			if (err == nil) != tc.ok || tc.ok && (got.source.String() != tc.address || got.routeDev != tc.device || got.port != port) {
				t.Fatalf("probe=%+v err=%v", got, err)
			}
		})
	}
	explicit, err := resolveRPSProbe(context.Background(), port, "192.0.2.7", "", dst, parentSourceProbe{})
	if err != nil || explicit.routeDev != port || explicit.source.String() != "192.0.2.7" {
		t.Fatalf("explicit source: %+v %v", explicit, err)
	}
}
