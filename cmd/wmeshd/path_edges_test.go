package main

import (
	"reflect"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func pathTestID(last byte) wmproto.NodeID {
	var id wmproto.NodeID
	id[0], id[15] = 0xa2, last
	return id
}

func pathTestMAC(last byte) [6]byte { return [6]byte{0x02, 0, 0, 0, 0, last} }

func pathTestNode(id wmproto.NodeID, ownMAC, peerMAC [6]byte, now time.Time) controller.Node {
	n := controller.Node{ID: id, LastReport: now}
	n.Radios[0] = wmproto.RadioRecord{Index: 3, MAC: ownMAC, Flags: wmproto.RadioBackhaul}
	n.NumRadios = 1
	n.Links[0] = wmproto.LinkRecord{
		LocalRadio: 3, Peer: peerMAC, RSSI: -48, Confidence: 200,
		Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional,
	}
	n.NumLinks = 1
	return n
}

func TestPathEdgesResolveExplicitRadioIdentities(t *testing.T) {
	now := time.Unix(1000, 0)
	root, relay, leaf := pathTestID(1), pathTestID(2), pathTestID(3)
	rootBSSID, relayMAC := pathTestMAC(1), pathTestMAC(2)
	// These NodeIDs deliberately bear no relation to the interface MACs.
	nodes := []controller.Node{
		pathTestNode(leaf, pathTestMAC(3), relayMAC, now.Add(-time.Second)),
		pathTestNode(relay, relayMAC, rootBSSID, now.Add(-time.Second)),
	}
	got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, nodes, now, 3*time.Second)
	if len(got) != 2 || got[0].From != relay || got[0].To != root ||
		got[1].From != leaf || got[1].To != relay {
		t.Fatalf("verified directed graph=%+v", got)
	}
	for _, e := range got {
		if !e.Verified || e.Cost != 1 || !e.SeenAt.Equal(now.Add(-time.Second)) {
			t.Fatalf("edge metadata=%+v", e)
		}
	}
	reversed := []controller.Node{nodes[1], nodes[0]}
	if other := pathEdgesFromReports(root, [][6]byte{rootBSSID}, reversed, now, 3*time.Second); !reflect.DeepEqual(other, got) {
		t.Fatalf("report order changed graph: %v versus %v", got, other)
	}
}

func TestPathEdgesFailClosedOnUnresolvedAndAmbiguousMAC(t *testing.T) {
	now := time.Unix(1000, 0)
	root, relay, other := pathTestID(1), pathTestID(2), pathTestID(3)
	rootBSSID := pathTestMAC(1)
	relayNode := pathTestNode(relay, pathTestMAC(2), rootBSSID, now)
	if got := pathEdgesFromReports(root, nil, []controller.Node{relayNode}, now, time.Second); len(got) != 0 {
		t.Fatalf("inferred root identity from NodeID: %+v", got)
	}
	// The live radio adapter currently reports zero MACs; no node-to-node
	// parent may be inferred from the relay's NodeID prefix in their absence.
	child := pathTestNode(other, [6]byte{}, [6]byte{}, now)
	if got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{child}, now, time.Second); len(got) != 0 {
		t.Fatalf("accepted zero peer MAC: %+v", got)
	}
	duplicate := pathTestNode(other, rootBSSID, pathTestMAC(99), now)
	if got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{relayNode, duplicate}, now, time.Second); len(got) != 0 {
		t.Fatalf("accepted MAC claimed by root and agent: %+v", got)
	}
}

func TestPathEdgesUseOwnedAPBSSIDButNotCandidateCache(t *testing.T) {
	now := time.Unix(1000, 0)
	root, relay, leaf := pathTestID(1), pathTestID(2), pathTestID(3)
	rootBSSID, relayBSSID := pathTestMAC(1), pathTestMAC(2)
	relayNode := pathTestNode(relay, [6]byte{}, rootBSSID, now)
	relayNode.HasPathTelemetry = true
	relayNode.PathTelemetry.APBSS[0] = pathtelemetry.APBSS{BSSID: relayBSSID}
	relayNode.PathTelemetry.NumAPBSS = 1
	leafNode := pathTestNode(leaf, [6]byte{}, relayBSSID, now)
	got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{relayNode, leafNode}, now, time.Second)
	if len(got) != 2 || got[1].From != leaf || got[1].To != relay {
		t.Fatalf("owned AP BSSID did not resolve parent: %+v", got)
	}
	relayNode.PathTelemetry.NumAPBSS = 0
	relayNode.PathTelemetry.Candidates[0] = pathtelemetry.Candidate{BSSID: relayBSSID}
	relayNode.PathTelemetry.NumCandidates = 1
	got = pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{relayNode, leafNode}, now, time.Second)
	if len(got) != 1 || got[0].From != relay {
		t.Fatalf("candidate cache asserted ownership: %+v", got)
	}
}

func TestPathEdgesV3PhysicalRadioMACDoesNotClaimAPOwnership(t *testing.T) {
	now := time.Unix(1000, 0)
	root, relay, leaf := pathTestID(1), pathTestID(2), pathTestID(3)
	rootBSSID, relayRadio, relayBSSID := pathTestMAC(1), pathTestMAC(2), pathTestMAC(12)
	relayNode := pathTestNode(relay, relayRadio, rootBSSID, now)
	relayNode.HasPathTelemetry = true
	relayNode.PathTelemetry.APBSS[0] = pathtelemetry.APBSS{BSSID: relayBSSID}
	relayNode.PathTelemetry.NumAPBSS = 1
	leafNode := pathTestNode(leaf, pathTestMAC(3), relayRadio, now)
	if got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{relayNode, leafNode}, now, time.Second); len(got) != 1 || got[0].From != relay {
		t.Fatalf("v3 physical radio MAC asserted AP ownership: %+v", got)
	}
	leafNode.Links[0].Peer = relayBSSID
	if got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{relayNode, leafNode}, now, time.Second); len(got) != 2 || got[1].From != leaf || got[1].To != relay {
		t.Fatalf("v3 owned BSSID did not resolve: %+v", got)
	}
}

func TestPathEdgesRejectUnusableObservations(t *testing.T) {
	now := time.Unix(1000, 0)
	root, relay := pathTestID(1), pathTestID(2)
	rootBSSID := pathTestMAC(1)
	base := pathTestNode(relay, pathTestMAC(2), rootBSSID, now)
	if got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{base}, now, time.Second); len(got) != 1 {
		t.Fatalf("valid observation rejected: %+v", got)
	}
	tests := map[string]func(*controller.Node){
		"silent":                   func(n *controller.Node) { n.Stale = true },
		"telemetry stale":          func(n *controller.Node) { n.TelemetryStale = true },
		"old report":               func(n *controller.Node) { n.LastReport = now.Add(-2 * time.Second) },
		"old link in fresh report": func(n *controller.Node) { n.LastReport = now.Add(-500 * time.Millisecond); n.Links[0].AgeMs = 501 },
		"future report":            func(n *controller.Node) { n.LastReport = now.Add(time.Second) },
		"approximate":              func(n *controller.Node) { n.Links[0].Flags |= wmproto.LinkApprox },
		"one-sided":                func(n *controller.Node) { n.Links[0].Flags &^= wmproto.LinkBidirectional },
		"not backhaul":             func(n *controller.Node) { n.Links[0].Flags &^= wmproto.LinkBackhaul },
		"low confidence":           func(n *controller.Node) { n.Links[0].Confidence = 199 },
		"wrong radio":              func(n *controller.Node) { n.Links[0].LocalRadio = 4 },
		"radio not BH":             func(n *controller.Node) { n.Radios[0].Flags = 0 },
		"unknown peer":             func(n *controller.Node) { n.Links[0].Peer = pathTestMAC(99) },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			n := base
			edit(&n)
			if got := pathEdgesFromReports(root, [][6]byte{rootBSSID}, []controller.Node{n}, now, time.Second); len(got) != 0 {
				t.Fatalf("unusable report produced edge: %+v", got)
			}
		})
	}
}
