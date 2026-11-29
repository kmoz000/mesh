//go:build linux

package main

import (
	"net/netip"
	"testing"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestRuntimeParentTrialOptInAndMissingProofFailClosed(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{SSID: "mesh", SAEPassword: "key", Phy: 2, IfName: "mesh0"}}
	base := parentTrialRuntimeConfig{Enabled: true, ProtocolV3: true,
		TargetNode: wmproto.NodeID{1}, TargetBSSID: [6]byte{2, 1, 2, 3, 4, 6},
		RootIP: "192.0.2.1", SourceIP: "192.0.2.10"}
	if worker, err := newRuntimeParentTrialWorker(parentTrialRuntimeConfig{}, m); err != nil || worker != nil {
		t.Fatalf("default path actuation enabled: %v %v", worker, err)
	}
	missingAuth := &backhaulManager{cfg: m.cfg}
	missingAuth.cfg.SAEPassword = ""
	if worker, err := newRuntimeParentTrialWorker(base, missingAuth); err == nil || worker != nil {
		t.Fatal("trial worker accepted a backhaul with no executable security profile")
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
	if worker.Queue(d) || worker.Snapshot().Readiness.Present || m.parentTrialInProgress() {
		t.Fatal("worker accepted directive without owned profile and local readiness")
	}
}

func TestRuntimeParentMeasurementRequiresExplicitBoundedEndpoint(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{SSID: "mesh", SAEPassword: "key", Phy: 2, IfName: "mesh0"}}
	base := parentTrialRuntimeConfig{Enabled: true, ProtocolV3: true,
		TargetNode: wmproto.NodeID{1}, TargetBSSID: [6]byte{2, 1, 2, 3, 4, 6},
		RootIP: "192.0.2.1", SourceIP: "192.0.2.10",
		Measure: parentTrialMeasureConfig{Enabled: true, Destination: "192.0.2.20",
			Port: 8080, Resource: "/fixed.bin", Bytes: 4 << 20}}
	if w, err := newRuntimeParentTrialWorker(base, m); err != nil || w == nil {
		t.Fatalf("complete measurement envelope rejected: worker=%v err=%v", w, err)
	}
	for _, change := range []func(*parentTrialRuntimeConfig){
		func(c *parentTrialRuntimeConfig) { c.Measure.Destination = "" },
		func(c *parentTrialRuntimeConfig) { c.Measure.Port = 0 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Resource = "http://other/" },
		func(c *parentTrialRuntimeConfig) { c.Measure.Bytes = 0 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Bytes = backhaul.MaxParentSampleBytes + 1 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Destination = c.SourceIP },
	} {
		bad := base
		change(&bad)
		if w, err := newRuntimeParentTrialWorker(bad, m); err == nil || w != nil {
			t.Fatalf("invalid measurement envelope accepted: %+v", bad.Measure)
		}
	}
}

func TestParentTrialSecurityFollowsConfiguredProfileAndRejectsDowngrade(t *testing.T) {
	for _, cfg := range []backhaul.Config{{}, {SSID: "mesh"}, {SAEPassword: "key"}} {
		if _, ok := configuredParentTrialSecurity(cfg); ok {
			t.Fatalf("incomplete configured profile admitted: %+v", cfg)
		}
	}
	required, ok := configuredParentTrialSecurity(backhaul.Config{SSID: "mesh", SAEPassword: "key"})
	if !ok || required.AKM != pathtelemetry.AKMSAE || required.PMF != 2 {
		t.Fatalf("unexpected required profile: %+v", required)
	}
	for _, test := range []struct {
		name string
		got  pathtelemetry.Security
		want bool
	}{
		{"SAE required PMF", pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true, PMF: 2, PMFKnown: true}, true},
		{"transition AP can use SAE", pathtelemetry.Security{AKM: pathtelemetry.AKMSAE | pathtelemetry.AKMPSK, AKMKnown: true, PMF: 2, PMFKnown: true}, true},
		{"PSK only", pathtelemetry.Security{AKM: pathtelemetry.AKMPSK, AKMKnown: true, PMF: 2, PMFKnown: true}, false},
		{"optional PMF", pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true, PMF: 1, PMFKnown: true}, false},
		{"unknown PMF", pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true}, false},
		{"unknown AKM", pathtelemetry.Security{PMF: 2, PMFKnown: true}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := candidateSupportsTrialSecurity(test.got, required); got != test.want {
				t.Fatalf("candidate security %+v accepted=%v want=%v", test.got, got, test.want)
			}
		})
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
