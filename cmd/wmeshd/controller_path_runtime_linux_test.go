//go:build linux

package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/wmproto"
)

func TestObservedAppliedParentsRequiresUniqueFreshBSSIDOwner(t *testing.T) {
	root, local, nodes, _, _, now, policy := pathDecisionFixture()
	relay, leaf := nodes[0].ID, nodes[1].ID
	got := observedAppliedParents(root, local, nodes, nil, now, policy.MaxAge)
	if len(got) != 2 || got[relay].Parent != root || got[leaf].Parent != relay ||
		!got[relay].Verified || !got[leaf].Verified {
		t.Fatalf("current tree missing: %+v", got)
	}
	nodes[1].Links[1] = nodes[1].Links[0]
	nodes[1].Links[1].Peer = local.APBSS[0].BSSID
	nodes[1].NumLinks = 2
	got = observedAppliedParents(root, local, nodes, got, now, policy.MaxAge)
	if _, ok := got[leaf]; ok {
		t.Fatalf("ambiguous two-parent child retained: %+v", got)
	}
	nodes[1].NumLinks = 1
	nodes[0].PathTelemetry.APBSS[0].BSSID = local.APBSS[0].BSSID
	got = observedAppliedParents(root, local, nodes, nil, now, policy.MaxAge)
	if _, ok := got[leaf]; ok {
		t.Fatalf("duplicate BSSID owner created parent: %+v", got)
	}
}

func TestObservedAppliedParentsKeepsRecentLossButExpiresOldState(t *testing.T) {
	root, local, nodes, _, _, now, policy := pathDecisionFixture()
	leaf := nodes[1].ID
	prev := map[wmproto.NodeID]coord.AppliedParent{leaf: {
		Parent: nodes[0].ID, SeenAt: now.Add(-time.Second), Verified: true}}
	nodes[1].NumLinks = 0
	got := observedAppliedParents(root, local, nodes, prev, now, policy.MaxAge)
	if got[leaf].Parent != nodes[0].ID {
		t.Fatalf("recent applied parent lost immediately: %+v", got)
	}
	got = observedAppliedParents(root, local, nodes, prev, now.Add(5*time.Second), policy.MaxAge)
	if _, ok := got[leaf]; ok {
		t.Fatalf("expired applied parent retained: %+v", got)
	}
}

func TestCachedRootParentProofIsFreshAndRootOnly(t *testing.T) {
	now := time.Now()
	root, child, remote := pathTestID(1), pathTestID(3), pathTestID(2)
	bssid := pathTestMAC(1)
	p := &cachedRootParentProof{root: root,
		bindings: map[wmproto.NodeID][6]byte{child: pathTestMAC(3)},
		can:      map[[6]byte]time.Time{bssid: now},
		seen:     map[pathStationKey]time.Time{{node: child, bssid: bssid}: now}}
	if !p.CanObserve(child, root, bssid) || p.CanObserve(child, remote, bssid) ||
		p.CanObserve(pathTestID(4), root, bssid) {
		t.Fatal("wrong root proof capability")
	}
	if at, ok := p.Observe(child, root, bssid, now); !ok || at != now {
		t.Fatalf("fresh proof missing at=%v ok=%v", at, ok)
	}
	p.seen[pathStationKey{node: child, bssid: bssid}] = now.Add(100 * time.Millisecond)
	if at, ok := p.Observe(child, root, bssid, now); !ok || at != now.Add(100*time.Millisecond) {
		t.Fatalf("bounded post-tick readback rejected at=%v ok=%v", at, ok)
	}
	p.seen[pathStationKey{node: child, bssid: bssid}] = now.Add(2 * time.Second)
	if _, ok := p.Observe(child, root, bssid, now); ok {
		t.Fatal("future station proof accepted")
	}
	p.seen[pathStationKey{node: child, bssid: bssid}] = now
	if _, ok := p.Observe(child, root, bssid, now.Add(4*time.Second)); ok {
		t.Fatal("stale station proof accepted")
	}
}
