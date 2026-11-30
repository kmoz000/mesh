package controller

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type claimStoreMock struct {
	snapshot ClaimSnapshot
	exists   bool
	fail     bool
}

func (s *claimStoreMock) Load() (ClaimSnapshot, bool, error) {
	return cloneClaims(s.snapshot), s.exists, nil
}
func (s *claimStoreMock) CompareAndSwap(expected ClaimSnapshot, next ClaimSnapshot) error {
	if s.fail || !sameClaimSnapshot(s.snapshot, expected) {
		return ErrClaimStore
	}
	s.snapshot, s.exists = cloneClaims(next), true
	return nil
}

func claimController(t *testing.T, store *claimStoreMock) (*Controller, wmproto.NodeID) {
	t.Helper()
	c, err := New(wmproto.NetworkID{1}, wmproto.NodeID{9}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := wmproto.NodeID{1}
	if err := c.AddAgent(id, 1, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableClientClaimStore(store); err != nil {
		t.Fatal(err)
	}
	return c, id
}

func completeClaim() pathtelemetry.ClientRoute {
	return pathtelemetry.ClientRoute{Present: true, Prefix: netip.MustParsePrefix("192.168.201.0/24"),
		Gateway: netip.MustParseAddr("192.168.201.1"), BackhaulIP: netip.MustParseAddr("10.98.98.2"),
		ClientIf: "br-client", BackhaulIf: "wmbhsta0", ParentBSSID: [6]byte{2, 3, 4, 5, 6, 7},
		DHCPGeneration: 4, LeaseGeneration: 9, Flags: pathtelemetry.RequiredClientRouteFlags}
}

func TestClaimLedgerSurvivesControllerRebuildAndBlocksDuplicate(t *testing.T) {
	store := &claimStoreMock{}
	c, id := claimController(t, store)
	now := time.Unix(1000, 0)
	r := completeClaim()
	if err := c.persistClientClaim(id, r, now); err != nil {
		t.Fatal(err)
	}
	if store.snapshot.Revision != 2 || len(store.snapshot.Claims) != 1 {
		t.Fatal("claim not persisted")
	}
	c2, _ := claimController(t, store)
	other := wmproto.NodeID{2}
	if err := c2.AddAgent(other, 1, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if err := c2.checkClientRouteClaim(other, r); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate prefix after restart accepted: %v", err)
	}
	if err := c2.persistClientClaim(id, r, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if store.snapshot.Revision != 2 {
		t.Fatal("unchanged Report caused flash write")
	}
}

func TestClaimReleaseRequiresExactFreshAbsenceAndTombstoneBlocksReplay(t *testing.T) {
	store := &claimStoreMock{}
	c, id := claimController(t, store)
	now := time.Unix(2000, 0)
	r := completeClaim()
	if err := c.persistClientClaim(id, r, now); err != nil {
		t.Fatal(err)
	}
	p := ClientClaimReleaseProof{AgentID: id, Prefix: r.Prefix,
		DHCPGeneration: r.DHCPGeneration, LeaseGeneration: r.LeaseGeneration,
		ReleaseID: 1, ObservedAt: now.Add(time.Second),
		RootReturnRouteAbsent: true, RelayRulesAbsent: true, RelayDHCPStopped: true,
		NoActiveLeases: true, RootDHCPExcludes: true, PeerIdentityVerified: true}
	bad := p
	bad.NoActiveLeases = false
	if err := c.ReleaseClientClaim(bad, now.Add(time.Second)); err != ErrClaimRelease {
		t.Fatalf("released live lease: %v", err)
	}
	stale := p
	stale.ObservedAt = now.Add(-4 * time.Second)
	if err := c.ReleaseClientClaim(stale, now.Add(time.Second)); err != ErrClaimRelease {
		t.Fatalf("stale release accepted: %v", err)
	}
	wrong := p
	wrong.AgentID = wmproto.NodeID{2}
	if err := c.ReleaseClientClaim(wrong, now.Add(time.Second)); err != ErrClaimRelease {
		t.Fatalf("wrong identity released claim: %v", err)
	}
	wrong = p
	wrong.LeaseGeneration++
	if err := c.ReleaseClientClaim(wrong, now.Add(time.Second)); err != ErrClaimRelease {
		t.Fatalf("wrong lease generation released claim: %v", err)
	}
	if err := c.ReleaseClientClaim(p, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := c.ReleaseClientClaim(p, now.Add(time.Second)); err != ErrClaimRelease {
		t.Fatalf("replayed release: %v", err)
	}
	c2, _ := claimController(t, store)
	if err := c2.checkClientRouteClaim(id, r); err != ErrDuplicate {
		t.Fatalf("old claim replayed after reboot: %v", err)
	}
	r.DHCPGeneration++
	r.LeaseGeneration++
	r.Prefix = netip.MustParsePrefix("192.168.202.0/24")
	r.Gateway = netip.MustParseAddr("192.168.202.1")
	r.BackhaulIP = netip.MustParseAddr("10.98.99.2")
	r.ParentBSSID[5]++
	if err := c2.persistClientClaim(id, r, now.Add(2*time.Second)); err != nil {
		t.Fatalf("verified post-release migration rejected: %v", err)
	}
	if !store.snapshot.Claims[0].Active || store.snapshot.Revision != 4 {
		t.Fatal("reactivation not durable")
	}
}

func TestClaimLedgerRejectsExternalRevisionChange(t *testing.T) {
	store := &claimStoreMock{}
	c, id := claimController(t, store)
	now := time.Unix(3000, 0)
	r := completeClaim()
	if err := c.persistClientClaim(id, r, now); err != nil {
		t.Fatal(err)
	}
	store.snapshot.Revision++ // another controller or tampering changed disk
	if err := c.checkClientRouteClaim(id, r); err != ErrClaimStore {
		t.Fatalf("stale in-memory ledger accepted: %v", err)
	}
	if err := c.persistClientClaim(id, r, now.Add(time.Second)); err != ErrClaimStore {
		t.Fatalf("unchanged Report bypassed CAS freshness: %v", err)
	}
	store.snapshot.Revision--
	store.snapshot.Claims[0].Route.BackhaulIP = netip.MustParseAddr("10.98.98.3")
	if err := c.checkClientRouteClaim(id, r); err != ErrClaimStore {
		t.Fatalf("same-revision content tampering accepted: %v", err)
	}
}

func TestClaimLedgerBindsBackhaulAndParentIdentity(t *testing.T) {
	store := &claimStoreMock{}
	c, id := claimController(t, store)
	now := time.Unix(4000, 0)
	r := completeClaim()
	if err := c.persistClientClaim(id, r, now); err != nil {
		t.Fatal(err)
	}
	changed := r
	changed.BackhaulIP = netip.MustParseAddr("10.98.98.3")
	changed.DHCPGeneration++
	changed.LeaseGeneration++
	if err := c.checkClientRouteClaim(id, changed); err != ErrDuplicate {
		t.Fatalf("changed backhaul owner accepted: %v", err)
	}
	changed = r
	changed.ParentBSSID[5]++
	if err := c.checkClientRouteClaim(id, changed); err != ErrDuplicate {
		t.Fatalf("changed exact parent accepted: %v", err)
	}
}

func TestClaimLedgerRejectsWrongControllerAndUnknownAgentOnRebuild(t *testing.T) {
	store := &claimStoreMock{exists: true, snapshot: ClaimSnapshot{
		Schema: 1, Controller: wmproto.NodeID{8}, Network: wmproto.NetworkID{1}, Revision: 2}}
	c, err := New(wmproto.NetworkID{1}, wmproto.NodeID{9}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddAgent(wmproto.NodeID{1}, 1, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableClientClaimStore(store); err != ErrClaimStore {
		t.Fatalf("wrong controller ledger accepted: %v", err)
	}
	store.snapshot.Controller = c.self
	store.snapshot.Claims = []ClientClaim{{AgentID: wmproto.NodeID{2}, Route: completeClaim(),
		Active: true, AcceptedAt: time.Unix(1000, 0)}}
	if err := c.EnableClientClaimStore(store); err != ErrClaimStore {
		t.Fatalf("unknown agent claim accepted: %v", err)
	}
}
