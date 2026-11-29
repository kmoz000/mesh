package controller

import (
	"net/netip"
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestRouteControllerPrepareCommitWithdrawGates(t *testing.T) {
	now := time.Unix(12000, 0)
	c := &Controller{protocolV3: true, routeDirectives: true}
	id, boot := wmproto.NodeID{1}, wmproto.BootID{2}
	c.agents[0] = agentCfg{used: true, id: id, havePinned: true, pinnedBoot: boot}
	c.claimStore = &claimStoreMock{}
	r := pathtelemetry.ClientRoute{Present: true,
		Prefix: netip.MustParsePrefix("192.168.201.0/24"), Gateway: netip.MustParseAddr("192.168.201.1"),
		BackhaulIP: netip.MustParseAddr("10.98.98.2"), ClientIf: "br-client", BackhaulIf: "wmbhsta0",
		ParentBSSID: [6]byte{2, 3, 4, 5, 6, 7}, DHCPGeneration: 4, LeaseGeneration: 9,
		Flags: pathtelemetry.RequiredClientRouteFlags}
	c.nodes[0] = nodeRecord{used: true, Node: Node{ID: id, Boot: boot, Sequence: 10,
		LastReport: now, HasPathTelemetry: true,
		PathTelemetry: pathtelemetry.Extras{ClientRoute: r}, ClientRouteClaim: r}}
	c.claims = ClaimSnapshot{Revision: 1, Claims: []ClientClaim{{AgentID: id, Route: r, Active: true, AcceptedAt: now}}}
	c.claimStore = &claimStoreMock{snapshot: c.claims, exists: true}
	hash, err := pathtelemetry.ClientRouteDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	d := wmproto.RouteDirective{ID: 11, Phase: wmproto.RoutePrepare, ClientPrefix: r.Prefix,
		ClientGateway: r.Gateway, DHCPGeneration: 4, LeaseGeneration: 9, PlanHash: hash, TrialSeconds: 10}
	root := RootRouteReadback{ObservedAt: now, Prefix: r.Prefix, RootDHCPExcludes: true,
		NoForeignReturnRoute: true, BackhaulPeerVerified: true, Forwarding: true}
	if err := c.ArmRouteDirective(id, boot, 10, d, root, now); err != nil {
		t.Fatal(err)
	}
	if err := c.ArmRouteDirective(id, boot, 10, d, root, now); err != ErrRouteNotReady {
		t.Fatalf("duplicate prepare accepted: %v", err)
	}
	p := &c.agents[0].routeTxn
	p.lastIssuedReportSeq = 11
	p.outcome = pathtelemetry.RouteOutcome{Present: true, ID: 11, Phase: 1,
		Status: pathtelemetry.RoutePrepared, PlanHash: hash, DHCPGeneration: 4, LeaseGeneration: 9}
	c.nodes[0].Sequence, c.nodes[0].LastReport = 12, now.Add(time.Second)
	d.Phase = wmproto.RouteCommit
	root.ObservedAt, root.RootHalfPrepared = now.Add(time.Second), true
	if err := c.ArmRouteDirective(id, boot, 12, d, root, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if c.agents[0].routeTxn.previousOutcome.Status != pathtelemetry.RoutePrepared {
		t.Fatal("prepared acknowledgment was not bound to commit")
	}
	if err := c.checkRouteOutcome(&c.agents[0], wmproto.Header{Boot: boot, Sequence: 13},
		c.agents[0].routeTxn.previousOutcome); err != nil {
		t.Fatalf("carried-over outcome rejected before new Ack: %v", err)
	}
	c.nodes[0].Sequence, c.nodes[0].LastReport = 14, now.Add(2*time.Second)
	d.Phase = wmproto.RouteWithdraw
	if err := c.ArmRouteDirective(id, boot, 14, d, RootRouteReadback{}, now.Add(2*time.Second)); err != nil {
		t.Fatalf("emergency withdraw requires positive root readiness: %v", err)
	}
	p = &c.agents[0].routeTxn
	p.outcome = pathtelemetry.RouteOutcome{Present: true, ID: d.ID, Phase: 3,
		Status: pathtelemetry.RouteWithdrawn, PlanHash: d.PlanHash,
		DHCPGeneration: d.DHCPGeneration, LeaseGeneration: d.LeaseGeneration}
	p.outcomeAt = now.Add(3 * time.Second)
	c.nodes[0].LastReport = p.outcomeAt
	proof := RouteWithdrawalReadback{ObservedAt: now.Add(4 * time.Second),
		RootReturnRouteAbsent: true, RelayRulesAbsent: true}
	if err := c.ResolveRouteDirective(id, RouteWithdrawalReadback{ObservedAt: proof.ObservedAt,
		RootReturnRouteAbsent: true}, now.Add(4*time.Second)); err != ErrRouteNotReady {
		t.Fatalf("incomplete rollback proof accepted: %v", err)
	}
	if err := c.ResolveRouteDirective(id, proof, now.Add(4*time.Second)); err != nil {
		t.Fatalf("independent withdrawal proof rejected: %v", err)
	}
	if p.active {
		t.Fatal("route transaction remained active after exact absence proof")
	}
}
