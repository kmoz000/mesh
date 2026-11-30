//go:build linux

package main

import (
	"net/netip"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/radio"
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
	m.mlo.cfg = backhaul.MLOConfig{SSID: "configured", MLDIfName: "wmbhmld0",
		Links: []backhaul.MLOLinkConfig{{IfName: "wmbhml0"}, {IfName: "wmbhml1"}}}
	if configured, err := newRuntimeParentTrialWorker(base, m); err != nil || configured == nil {
		t.Fatalf("configured MLO must leave capable worker installed: %v", err)
	}
	d := wmproto.PathDirective{ID: 4, TargetNode: base.TargetNode,
		TargetBSSID: base.TargetBSSID, Radio: 2, FrequencyMHz: 5955, TrialSeconds: 5}
	if worker.Queue(d) || worker.Snapshot().Readiness.Present || m.parentTrialInProgress() {
		t.Fatal("worker accepted directive without owned profile and local readiness")
	}
}

func TestDiscoveredParentTrialRequiresSeparateOptInAndNoFixedTarget(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{SSID: "mesh", SAEPassword: "key", Phy: 2, IfName: "mesh0"}}
	dynamic := parentTrialRuntimeConfig{Enabled: true, ProtocolV3: true,
		DynamicTargets: true, RootIP: "192.0.2.1", SourceIP: "192.0.2.10"}
	if w, err := newRuntimeParentTrialWorker(dynamic, m); err != nil || w == nil {
		t.Fatalf("dynamic envelope rejected: worker=%v err=%v", w, err)
	}
	bad := dynamic
	bad.TargetNode = wmproto.NodeID{1}
	if w, err := newRuntimeParentTrialWorker(bad, m); err == nil || w != nil {
		t.Fatal("mixed fixed and discovered target accepted")
	}
	bad = dynamic
	bad.ProtocolV3 = false
	if w, err := newRuntimeParentTrialWorker(bad, m); err == nil || w != nil {
		t.Fatal("discovered target without authenticated v3 accepted")
	}
}

func TestParentCapableWaitsForLocalSource(t *testing.T) {
	manager := &backhaulManager{cfg: backhaul.Config{SSID: "mesh", SAEPassword: "key", Phy: 2, IfName: "mesh0"}}
	cfg := parentTrialRuntimeConfig{Enabled: true, ProtocolV3: true, DynamicTargets: true,
		RootIP: "192.0.2.1", DiscoverSource: true,
		Measure: parentTrialMeasureConfig{Enabled: true, Destination: "192.0.2.1",
			Port: 8080, Resource: "/probe.bin", Bytes: backhaul.MinParentSampleBytes}}
	worker, err := newRuntimeParentTrialWorker(cfg, manager)
	if err != nil || worker == nil {
		t.Fatalf("worker before association: %v", err)
	}
	ready, _ := runtimeParentReadiness(cfg, manager, &parentDiscovery{})
	if ready.Present || worker.Queue(wmproto.PathDirective{ID: 1}) {
		t.Fatal("worker armed without an owned association")
	}
	for _, change := range []func(*parentTrialRuntimeConfig){
		func(c *parentTrialRuntimeConfig) { c.SourceIP = "192.0.2.3" },
		func(c *parentTrialRuntimeConfig) { c.RootIP = "2001:db8::1" },
		func(c *parentTrialRuntimeConfig) { c.RootIP = "127.0.0.1" },
		func(c *parentTrialRuntimeConfig) { c.Measure.Destination = "2001:db8::2" },
		func(c *parentTrialRuntimeConfig) { c.Measure.Port = 0 },
		func(c *parentTrialRuntimeConfig) { c.Measure.BudgetMS = -1 },
		func(c *parentTrialRuntimeConfig) { c.Measure.BudgetMS = 999 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Enabled = false; c.Measure.BudgetMS = 10 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Bytes = 8 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Resource = "other" },
	} {
		bad := cfg
		change(&bad)
		if err := bad.validateProbeConfig("mesh0"); err == nil {
			t.Errorf("accepted invalid deferred source config %+v", bad)
		}
	}
	cfg.DiscoverSource = false
	cfg.SourceIP, cfg.RootIP = "2001:db8:0:0::a", "2001:db8::1"
	cfg.Measure.Destination = "2001:db8::a"
	if err := cfg.validateProbeConfig("mesh0"); err == nil {
		t.Error("accepted equivalent source and measurement destination")
	}
}

func TestDiscoveredParentCandidateIsFreshCompatibleUniqueAndDeterministic(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	current := backhaul.ParentAssociation{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, SSID: "mesh", FrequencyMHz: 5955}
	required, ok := configuredParentTrialSecurity(backhaul.Config{SSID: "mesh", SAEPassword: "key"})
	if !ok {
		t.Fatal("missing configured security")
	}
	makeCandidate := func(last byte, signal int) backhaul.Candidate {
		return backhaul.Candidate{BSSID: [6]byte{2, 1, 2, 3, 4, last}, SSID: "mesh",
			FrequencyMHz: 5955, SignalDBm: signal, AKMAdvertised: "SAE", PMF: 2,
			PMFKnown: true, ObservedAt: now.Add(-time.Second)}
	}
	weak, strong := makeCandidate(6, -60), makeCandidate(7, -45)
	chosen, ok := selectRuntimeParentCandidate([]backhaul.Candidate{weak, strong}, 2,
		current, required, [6]byte{}, true, now)
	if !ok || chosen.BSSID != strong.BSSID {
		t.Fatalf("did not select fresh stronger BSS: %+v %v", chosen, ok)
	}
	// An ambiguous strongest BSSID cannot be published; use the other
	// independently unique candidate instead.
	chosen, ok = selectRuntimeParentCandidate([]backhaul.Candidate{weak, strong, strong}, 2,
		current, required, [6]byte{}, true, now)
	if !ok || chosen.BSSID != weak.BSSID {
		t.Fatalf("ambiguous BSS admitted: %+v %v", chosen, ok)
	}
	weak.SignalDBm = strong.SignalDBm
	chosen, ok = selectRuntimeParentCandidate([]backhaul.Candidate{strong, weak}, 2,
		current, required, [6]byte{}, true, now)
	if !ok || chosen.BSSID != weak.BSSID {
		t.Fatalf("tie was not deterministic: %+v %v", chosen, ok)
	}
	for name, edit := range map[string]func(*backhaul.Candidate){
		"stale":           func(c *backhaul.Candidate) { c.ObservedAt = now.Add(-4 * time.Second) },
		"wrong SSID":      func(c *backhaul.Candidate) { c.SSID = "foreign" },
		"PSK only":        func(c *backhaul.Candidate) { c.AKMAdvertised = "PSK" },
		"unknown PMF":     func(c *backhaul.Candidate) { c.PMFKnown = false },
		"multicast BSSID": func(c *backhaul.Candidate) { c.BSSID[0] = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := strong
			edit(&candidate)
			if c, ok := selectRuntimeParentCandidate([]backhaul.Candidate{candidate}, 2,
				current, required, [6]byte{}, true, now); ok {
				t.Fatalf("unsafe discovered BSS admitted: %+v", c)
			}
		})
	}
	chosen, ok = selectRuntimeParentCandidate([]backhaul.Candidate{weak, strong}, 2,
		current, required, weak.BSSID, false, now)
	if !ok || chosen.BSSID != weak.BSSID {
		t.Fatalf("fixed target envelope ignored: %+v %v", chosen, ok)
	}
}

func TestDynamicReadinessRotatesAcrossExactEligibleBSSIDs(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	current := backhaul.ParentAssociation{BSSID: [6]byte{2, 0, 0, 0, 0, 1}, SSID: "mesh", FrequencyMHz: 5955}
	required, ok := configuredParentTrialSecurity(backhaul.Config{SSID: "mesh", SAEPassword: "key"})
	if !ok {
		t.Fatal("missing configured security")
	}
	makeCandidate := func(last byte, signal int) backhaul.Candidate {
		return backhaul.Candidate{BSSID: [6]byte{2, 0, 0, 0, 0, last}, SSID: "mesh",
			FrequencyMHz: 5955, SignalDBm: signal, AKMAdvertised: "SAE", PMF: 2,
			PMFKnown: true, ObservedAt: now.Add(-time.Second)}
	}
	strong, direct := makeCandidate(6, -35), makeCandidate(7, -55)
	first, ok := selectRuntimeParentCandidateNext([]backhaul.Candidate{direct, strong}, 2, current, required, [6]byte{}, now)
	if !ok || first.BSSID != strong.BSSID {
		t.Fatalf("first strongest=%+v %v", first, ok)
	}
	second, ok := selectRuntimeParentCandidateNext([]backhaul.Candidate{strong, direct}, 2, current, required, first.BSSID, now)
	if !ok || second.BSSID != direct.BSSID {
		t.Fatalf("weaker direct BSS remained hidden: %+v %v", second, ok)
	}
	third, ok := selectRuntimeParentCandidateNext([]backhaul.Candidate{direct, strong}, 2, current, required, second.BSSID, now)
	if !ok || third.BSSID != strong.BSSID {
		t.Fatalf("rotation did not wrap: %+v %v", third, ok)
	}
	// A duplicate BSSID is ambiguous even when it has the best signal.
	unique, ok := selectRuntimeParentCandidateNext([]backhaul.Candidate{strong, strong, direct}, 2, current, required, [6]byte{}, now)
	if !ok || unique.BSSID != direct.BSSID {
		t.Fatalf("ambiguous BSS advertised: %+v %v", unique, ok)
	}
	// A fixed envelope never rotates to a different BSSID.
	fixed, ok := selectRuntimeParentCandidate([]backhaul.Candidate{strong, direct}, 2, current, required, direct.BSSID, false, now)
	if !ok || fixed.BSSID != direct.BSSID {
		t.Fatalf("fixed target changed: %+v %v", fixed, ok)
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
		func(c *parentTrialRuntimeConfig) { c.Measure.BudgetMS = -1 },
		func(c *parentTrialRuntimeConfig) { c.Measure.BudgetMS = 999 },
		func(c *parentTrialRuntimeConfig) { c.Measure.Enabled = false; c.Measure.BudgetMS = 10 },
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

type timedScan struct{ age time.Duration }

func (r timedScan) CachedCandidates(ssid string, _ time.Duration) ([]backhaul.Candidate, error) {
	return []backhaul.Candidate{{BSSID: [6]byte{2, 2}, SSID: ssid, FrequencyMHz: 5180, SignalDBm: -50,
		ObservedAt: time.Now().Add(-r.age), AKMAdvertised: "SAE", PMFKnown: true, PMF: 2}}, nil
}
func (timedScan) CurrentParentAssociation() (backhaul.ParentAssociation, error) {
	return backhaul.ParentAssociation{SSID: "mesh", BSSID: [6]byte{2, 1}, FrequencyMHz: 5180}, nil
}
func TestParentTrialFreshnessAfterScanReadback(t *testing.T) {
	cfg := backhaul.Config{SSID: "mesh", SAEPassword: "key"}
	d := wmproto.PathDirective{TargetBSSID: [6]byte{2, 2}, Radio: 1, FrequencyMHz: 5180}
	if !freshExactParentCandidate(timedScan{}, cfg, d) {
		t.Fatal("fresh zero-age scan stamped during cache read was rejected")
	}
	if freshExactParentCandidate(timedScan{4 * time.Second}, cfg, d) {
		t.Fatal("expired scan accepted")
	}
}

func TestParentDiscoveryCyclesOnlyEnabledRadioChannels(t *testing.T) {
	var d parentDiscovery
	channels := []radio.Channel{{Freq: 5955, NoIR: true}, {Freq: 5180}, {Freq: 5200}, {Freq: 5200}, {Freq: 5220, Disabled: true}}
	for _, want := range []int{5180, 5200, 5180, 5955, 5180, 5200} {
		if got := d.nextFrequency(5180, channels); got != want {
			t.Fatalf("got %d, want %d", got, want)
		}
	}
	if got := d.nextFrequency(2412, nil); got != 2412 {
		t.Fatal(got)
	}
}
