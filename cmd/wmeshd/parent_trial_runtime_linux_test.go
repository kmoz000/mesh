//go:build linux

package main

import (
	"net/netip"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/wmproto"
)

func TestRuntimeParentTrialOptInAndMissingProofFailClosed(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{SSID: "mesh", Phy: 2, IfName: "mesh0"}}
	base := parentTrialRuntimeConfig{Enabled: true, ProtocolV3: true,
		TargetNode: wmproto.NodeID{1}, TargetBSSID: [6]byte{2, 1, 2, 3, 4, 6},
		RootIP: "192.0.2.1", SourceIP: "192.0.2.10"}
	if worker, err := newRuntimeParentTrialWorker(parentTrialRuntimeConfig{}, m); err != nil || worker != nil {
		t.Fatalf("default path actuation enabled: %v %v", worker, err)
	}
	for _, bad := range []parentTrialRuntimeConfig{
		{Enabled: true},
		{Enabled: true, ProtocolV3: true},
		func() parentTrialRuntimeConfig { x := base; x.RootIP = ""; return x }(),
		func() parentTrialRuntimeConfig { x := base; x.TargetBSSID = [6]byte{3, 1}; return x }(),
	} {
		if worker, err := newRuntimeParentTrialWorker(bad, m); err == nil || worker != nil {
			t.Fatalf("incomplete qualification accepted: %+v", bad)
		}
	}
	worker, err := newRuntimeParentTrialWorker(base, m)
	if err != nil || worker == nil {
		t.Fatalf("qualified worker rejected: %v", err)
	}
	d := wmproto.PathDirective{ID: 4, TargetNode: base.TargetNode,
		TargetBSSID: base.TargetBSSID, Radio: 2, FrequencyMHz: 5955, TrialSeconds: 5}
	if !worker.Queue(d) {
		t.Fatal("worker refused bounded directive")
	}
	deadline := time.After(time.Second)
	for {
		s := worker.Snapshot()
		if !s.Active {
			if s.Outcome.Status != wmproto.PathOutcomeRejected || m.parentTrialInProgress() {
				t.Fatalf("missing profile did not fail closed: %+v", s)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("worker blocked on missing profile")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestParentSourceMustBelongToCapturedSTAOrBridge(t *testing.T) {
	state := backhaul.ParentNetworkState{Addresses: []string{"10.4.0.2/24"},
		MasterAddresses: []string{"192.0.2.10/24"}}
	for _, addr := range []string{"10.4.0.2", "192.0.2.10"} {
		if !parentSourcePresent(state, netip.MustParseAddr(addr)) {
			t.Fatalf("retained source %s rejected", addr)
		}
	}
	if parentSourcePresent(state, netip.MustParseAddr("192.0.2.99")) {
		t.Fatal("foreign source accepted")
	}
}
