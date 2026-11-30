package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func candidateEdgeFixture() (time.Time, wmproto.NodeID, trustedRootPathAPs, []controller.Node, []pathReportExtras) {
	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	root, relay, leaf := pathTestID(1), pathTestID(2), pathTestID(3)
	sec := pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true, PMF: 2, PMFKnown: true}
	rootAP := pathtelemetry.APBSS{Radio: 1, BSSID: pathTestMAC(1), FrequencyMHz: 6595, SSID: "mesh", Security: sec}
	relayAP := pathtelemetry.APBSS{Radio: 2, BSSID: pathTestMAC(2), FrequencyMHz: 6595, SSID: "mesh", Security: sec}
	local := trustedRootPathAPs{Radios: []wmproto.RadioRecord{{Index: 1, Band: coord.Band6, Channel: 37, Width: 320, Flags: wmproto.RadioBackhaul}},
		APBSS: []pathtelemetry.APBSS{rootAP}, ObservedAt: now.Add(-time.Second), Verified: true}
	nodes := []controller.Node{{ID: relay, Boot: wmproto.BootID{2}, Sequence: 8, LastReport: now.Add(-time.Second), NumRadios: 1},
		{ID: leaf, Boot: wmproto.BootID{3}, Sequence: 9, LastReport: now.Add(-time.Second), NumRadios: 1}}
	nodes[0].Radios[0] = wmproto.RadioRecord{Index: 2, Band: coord.Band6, Channel: 37, Width: 160, Flags: wmproto.RadioBackhaul}
	nodes[1].Radios[0] = wmproto.RadioRecord{Index: 3, Band: coord.Band6, Channel: 37, Width: 80, Flags: wmproto.RadioBackhaul}
	reports := []pathReportExtras{{Node: relay, Boot: nodes[0].Boot, Sequence: 8, Authenticated: true,
		Extras: pathtelemetry.Extras{NumAPBSS: 1, APBSS: [pathtelemetry.MaxAPBSS]pathtelemetry.APBSS{relayAP},
			NumCandidates: 1, Candidates: [pathtelemetry.MaxCandidates]pathtelemetry.Candidate{{Radio: 2, BSSID: rootAP.BSSID, FrequencyMHz: 6595, SignalDBm: -50, AgeMS: 100, SSID: "mesh", Security: sec}}}},
		{Node: leaf, Boot: nodes[1].Boot, Sequence: 9, Authenticated: true,
			Extras: pathtelemetry.Extras{NumCandidates: 1, Candidates: [pathtelemetry.MaxCandidates]pathtelemetry.Candidate{{Radio: 3, BSSID: relayAP.BSSID, FrequencyMHz: 6595, SignalDBm: -52, AgeMS: 100, SSID: "mesh", Security: sec}}}}}
	return now, root, local, nodes, reports
}

func TestCandidateEdgesResolveOnlyOwnedAPIdentities(t *testing.T) {
	now, root, local, nodes, reports := candidateEdgeFixture()
	edges := pathCandidateEdgesFromReports(root, local, nodes, reports, now, 3*time.Second)
	if len(edges) != 2 || edges[0].From != nodes[0].ID || edges[0].To != root ||
		edges[1].From != nodes[1].ID || edges[1].To != nodes[0].ID {
		t.Fatalf("unexpected edges: %+v", edges)
	}
	// A remote candidate is not an AP ownership claim.
	local.APBSS = nil
	edges = pathCandidateEdgesFromReports(root, local, nodes, reports, now, 3*time.Second)
	if len(edges) != 1 || edges[0].From != nodes[1].ID || edges[0].To != nodes[0].ID {
		t.Fatalf("candidate invented root owner: %+v", edges)
	}
}

func TestCandidateEdgesRejectAmbiguityStaleAndUnboundExtras(t *testing.T) {
	for name, edit := range map[string]func(*trustedRootPathAPs, []controller.Node, []pathReportExtras, time.Time){
		"ambiguous BSSID owner": func(l *trustedRootPathAPs, n []controller.Node, r []pathReportExtras, _ time.Time) {
			r[0].Extras.APBSS[0].BSSID = l.APBSS[0].BSSID
		},
		"root AP stale": func(l *trustedRootPathAPs, _ []controller.Node, _ []pathReportExtras, now time.Time) {
			l.ObservedAt = now.Add(-4 * time.Second)
		},
		"root AP unverified": func(l *trustedRootPathAPs, _ []controller.Node, _ []pathReportExtras, _ time.Time) {
			l.Verified = false
		},
		"parent report stale": func(_ *trustedRootPathAPs, n []controller.Node, _ []pathReportExtras, now time.Time) {
			n[0].LastReport = now.Add(-4 * time.Second)
		},
		"unbound sequence": func(_ *trustedRootPathAPs, _ []controller.Node, r []pathReportExtras, _ time.Time) { r[0].Sequence++ },
		"unbound boot": func(_ *trustedRootPathAPs, _ []controller.Node, r []pathReportExtras, _ time.Time) {
			r[0].Boot = wmproto.BootID{9}
		},
		"unauthenticated extras": func(_ *trustedRootPathAPs, _ []controller.Node, r []pathReportExtras, _ time.Time) {
			r[0].Authenticated = false
		},
		"unknown security": func(l *trustedRootPathAPs, _ []controller.Node, _ []pathReportExtras, _ time.Time) {
			l.APBSS[0].Security.PMFKnown = false
		},
		"security mismatch": func(_ *trustedRootPathAPs, _ []controller.Node, r []pathReportExtras, _ time.Time) {
			r[0].Extras.Candidates[0].Security.AKM = pathtelemetry.AKMPSK
		},
	} {
		t.Run(name, func(t *testing.T) {
			now, root, local, nodes, reports := candidateEdgeFixture()
			edit(&local, nodes, reports, now)
			edges := pathCandidateEdgesFromReports(root, local, nodes, reports, now, 3*time.Second)
			for _, e := range edges {
				if e.To == root {
					t.Fatalf("unsafe root edge: %+v", edges)
				}
			}
		})
	}
}
