//go:build linux

package main

import (
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
)

func TestOrphanTakeoverDecision(t *testing.T) {
	now := time.Unix(1000, 0)
	idle := backhaul.LinkStatus{}
	scanning := backhaul.LinkStatus{Scanning: true, Reconnecting: true}
	cases := []struct {
		name         string
		since        time.Time
		wasScanning  bool
		optIn        bool
		ifname       string
		status       backhaul.LinkStatus
		statusErr    error
		wantSince    time.Time
		wantScanning bool
		wantTake     bool
	}{
		{"default preserves", now.Add(-time.Minute), false, false, "wmbhsta0", idle, nil, time.Time{}, false, false},
		{"idle starts grace", time.Time{}, false, true, "wmbhsta0", idle, nil, now, false, false},
		{"idle grace not elapsed", now.Add(-backhaulGrace + time.Nanosecond), false, true, "wmbhsta0", idle, nil, now.Add(-backhaulGrace + time.Nanosecond), false, false},
		{"idle exact grace", now.Add(-backhaulGrace), false, true, "wmbhsta0", idle, nil, now.Add(-backhaulGrace), false, true},
		{"scan starts long grace", time.Time{}, false, true, "wmbhsta0", scanning, nil, now, true, false},
		{"scan before bound", now.Add(-backhaulStuckScan + time.Nanosecond), true, true, "wmbhsta0", scanning, nil, now.Add(-backhaulStuckScan + time.Nanosecond), true, false},
		{"scan exact bound", now.Add(-backhaulStuckScan), true, true, "wmbhsta0", scanning, nil, now.Add(-backhaulStuckScan), true, true},
		{"scan to idle restarts short grace", now.Add(-time.Minute), true, true, "wmbhsta0", idle, nil, now, false, false},
		{"idle to scan restarts long grace", now.Add(-time.Minute), false, true, "wmbhsta0", scanning, nil, now, true, false},
		{"active association resets grace", now.Add(-time.Minute), true, true, "wmbhsta0", backhaul.LinkStatus{Associated: true}, nil, time.Time{}, false, false},
		{"matching association resets grace", now.Add(-time.Minute), true, true, "wmbhsta0", backhaul.LinkStatus{Matches: true, Associated: true}, nil, time.Time{}, false, false},
		{"handshake resets grace", now.Add(-time.Minute), true, true, "wmbhsta0", backhaul.LinkStatus{Reconnecting: true}, nil, time.Time{}, false, false},
		{"status error resets grace", now.Add(-time.Minute), true, true, "wmbhsta0", idle, errors.New("unreadable"), time.Time{}, false, false},
		{"other interface preserved", now.Add(-time.Minute), true, true, "wmbhsta1", scanning, nil, time.Time{}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			since, scanning, takeover := orphanTakeoverDecision(now, tc.since, tc.wasScanning, tc.optIn, tc.ifname, tc.status, tc.statusErr)
			if !since.Equal(tc.wantSince) || scanning != tc.wantScanning || takeover != tc.wantTake {
				t.Fatalf("since=%v scanning=%t takeover=%t; want since=%v scanning=%t takeover=%t",
					since, scanning, takeover, tc.wantSince, tc.wantScanning, tc.wantTake)
			}
		})
	}
}
