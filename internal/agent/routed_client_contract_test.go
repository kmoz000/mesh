package agent_test

import (
	"net/netip"
	"reflect"
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type fakeRouteExecutor struct {
	last    wmproto.RouteDirective
	outcome pathtelemetry.RouteOutcome
}

type testClaimStore struct {
	snapshot controller.ClaimSnapshot
	exists   bool
}

func (s *testClaimStore) Load() (controller.ClaimSnapshot, bool, error) {
	return s.snapshot, s.exists, nil
}
func (s *testClaimStore) CompareAndSwap(expected controller.ClaimSnapshot, next controller.ClaimSnapshot) error {
	if !reflect.DeepEqual(s.snapshot, expected) {
		return controller.ErrClaimStore
	}
	s.snapshot, s.exists = next, true
	return nil
}

func (w *fakeRouteExecutor) Queue(d wmproto.RouteDirective) bool {
	w.last = d
	status := pathtelemetry.RoutePrepared
	if d.Phase == wmproto.RouteCommit {
		status = pathtelemetry.RouteCommitted
	}
	if d.Phase == wmproto.RouteWithdraw {
		status = pathtelemetry.RouteWithdrawn
	}
	w.outcome = pathtelemetry.RouteOutcome{Present: true, ID: d.ID, Phase: uint8(d.Phase),
		Status: status, PlanHash: d.PlanHash, DHCPGeneration: d.DHCPGeneration,
		LeaseGeneration: d.LeaseGeneration}
	return true
}
func (w *fakeRouteExecutor) Snapshot() pathtelemetry.RouteOutcome { return w.outcome }
func (w *fakeRouteExecutor) ControllerEpochChanged()              { w.outcome = pathtelemetry.RouteOutcome{} }

func routedExtras() pathtelemetry.Extras {
	return pathtelemetry.Extras{ClientRoute: pathtelemetry.ClientRoute{Present: true,
		Prefix:     netip.MustParsePrefix("192.168.201.0/24"),
		Gateway:    netip.MustParseAddr("192.168.201.1"),
		BackhaulIP: netip.MustParseAddr("10.98.98.2"),
		ClientIf:   "br-client", BackhaulIf: "wmbhsta0",
		ParentBSSID:    [6]byte{2, 3, 4, 5, 6, 7},
		DHCPGeneration: 4, LeaseGeneration: 9, AgeMS: 5,
		Flags: pathtelemetry.RequiredClientRouteFlags}}
}

func TestAuthenticatedRoutePrepareRejectedWithoutExecutor(t *testing.T) {
	now := time.Unix(9000, 0)
	c := newController(t)
	c.EnableProtocolV3()
	c.EnableRouteDirectivesExperimental()
	if err := c.EnableClientClaimStore(&testClaimStore{}); err != nil {
		t.Fatal(err)
	}
	src := &cachedPathSource{extras: routedExtras()}
	a := pathAgent(t, agentID, src, true)
	prove(t, c, a, now)
	exchange(t, c, a, now)
	var nodes [1]controller.Node
	if c.Nodes(nodes[:]) != 1 || nodes[0].PathTelemetry.ClientRoute != src.extras.ClientRoute ||
		nodes[0].ClientRouteClaim != src.extras.ClientRoute {
		t.Fatalf("authenticated route report missing: %+v", nodes[0])
	}
	digest, err := pathtelemetry.ClientRouteDigest(src.extras.ClientRoute)
	if err != nil {
		t.Fatal(err)
	}
	d := wmproto.RouteDirective{ID: 11, Phase: wmproto.RoutePrepare,
		ClientPrefix: src.extras.ClientRoute.Prefix, ClientGateway: src.extras.ClientRoute.Gateway,
		DHCPGeneration: 4, LeaseGeneration: 9, PlanHash: digest, TrialSeconds: 10}
	root := controller.RootRouteReadback{ObservedAt: now, Prefix: d.ClientPrefix,
		RootDHCPExcludes: true, NoForeignReturnRoute: true,
		BackhaulPeerVerified: true, Forwarding: true}
	if err := c.ArmRouteDirective(agentID, nodes[0].Boot, nodes[0].Sequence, d, root, now); err != nil {
		t.Fatal(err)
	}
	exchange(t, c, a, now.Add(time.Second))   // authenticated extended Ack
	exchange(t, c, a, now.Add(2*time.Second)) // explicit no-executor outcome
	c.Nodes(nodes[:])
	o := nodes[0].PathTelemetry.RouteOutcome
	if !o.Present || o.ID != d.ID || o.Phase != uint8(wmproto.RoutePrepare) ||
		o.Status != pathtelemetry.RouteRejected || o.PlanHash != digest {
		t.Fatalf("missing explicit rejection: %+v", o)
	}
	if err := c.ArmRouteDirective(agentID, nodes[0].Boot, nodes[0].Sequence,
		wmproto.RouteDirective{ID: 11, Phase: wmproto.RouteCommit, ClientPrefix: d.ClientPrefix,
			ClientGateway: d.ClientGateway, DHCPGeneration: 4, LeaseGeneration: 9,
			PlanHash: digest, TrialSeconds: 10}, root, now.Add(2*time.Second)); err != controller.ErrRouteNotReady {
		t.Fatalf("commit accepted after rejected prepare: %v", err)
	}
	// DHCP evidence may disappear before withdrawal. The authenticated
	// withdraw path must remain available and must not require a fresh
	// positive readiness assertion or root route admission.
	src.extras.ClientRoute = pathtelemetry.ClientRoute{}
	d.Phase = wmproto.RouteWithdraw
	if err := c.ArmRouteDirective(agentID, nodes[0].Boot, nodes[0].Sequence,
		d, controller.RootRouteReadback{}, now.Add(2*time.Second)); err != nil {
		t.Fatalf("emergency withdrawal blocked: %v", err)
	}
	exchange(t, c, a, now.Add(2500*time.Millisecond))
	exchange(t, c, a, now.Add(3*time.Second))
	c.Nodes(nodes[:])
	o = nodes[0].PathTelemetry.RouteOutcome
	if o.Phase != uint8(wmproto.RouteWithdraw) || o.Status != pathtelemetry.RouteRejected ||
		!nodes[0].ClientRouteClaim.Present {
		t.Fatalf("withdraw outcome or durable DHCP claim lost: %+v", nodes[0])
	}
}

func TestAuthenticatedRoutePrepareCommitWithdrawWithMockWorker(t *testing.T) {
	now := time.Unix(10000, 0)
	c := newController(t)
	c.EnableProtocolV3()
	c.EnableRouteDirectivesExperimental()
	if err := c.EnableClientClaimStore(&testClaimStore{}); err != nil {
		t.Fatal(err)
	}
	src := &cachedPathSource{extras: routedExtras()}
	w := &fakeRouteExecutor{}
	a, err := agent.New(agent.Config{Network: netID, Self: agentID, Controller: ctrlID,
		KeyID: 3, Key: key, Neighbors: fakeNeighbors{}, RNG: &seqReader{n: 10},
		ProtocolV3: true, PathTelemetry: src, RouteTxn: w})
	if err != nil {
		t.Fatal(err)
	}
	prove(t, c, a, now)
	exchange(t, c, a, now)
	var nodes [1]controller.Node
	c.Nodes(nodes[:])
	r := src.extras.ClientRoute
	digest, err := pathtelemetry.ClientRouteDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	d := wmproto.RouteDirective{ID: 21, Phase: wmproto.RoutePrepare,
		ClientPrefix: r.Prefix, ClientGateway: r.Gateway, DHCPGeneration: r.DHCPGeneration,
		LeaseGeneration: r.LeaseGeneration, PlanHash: digest, TrialSeconds: 10}
	root := controller.RootRouteReadback{ObservedAt: now, Prefix: d.ClientPrefix,
		RootDHCPExcludes: true, NoForeignReturnRoute: true, BackhaulPeerVerified: true, Forwarding: true}
	if err := c.ArmRouteDirective(agentID, nodes[0].Boot, nodes[0].Sequence, d, root, now); err != nil {
		t.Fatal(err)
	}
	exchange(t, c, a, now.Add(time.Second))
	exchange(t, c, a, now.Add(1500*time.Millisecond))
	c.Nodes(nodes[:])
	if nodes[0].PathTelemetry.RouteOutcome.Status != pathtelemetry.RoutePrepared {
		t.Fatal("prepare acknowledgment missing")
	}
	d.Phase = wmproto.RouteCommit
	root.ObservedAt, root.RootHalfPrepared = now.Add(1500*time.Millisecond), true
	if err := c.ArmRouteDirective(agentID, nodes[0].Boot, nodes[0].Sequence, d, root, now.Add(1500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	exchange(t, c, a, now.Add(2*time.Second))
	exchange(t, c, a, now.Add(2500*time.Millisecond))
	c.Nodes(nodes[:])
	if nodes[0].PathTelemetry.RouteOutcome.Status != pathtelemetry.RouteCommitted {
		t.Fatal("commit acknowledgment missing")
	}
	d.Phase = wmproto.RouteWithdraw
	if err := c.ArmRouteDirective(agentID, nodes[0].Boot, nodes[0].Sequence, d,
		controller.RootRouteReadback{}, now.Add(2500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	exchange(t, c, a, now.Add(3*time.Second))
	exchange(t, c, a, now.Add(3500*time.Millisecond))
	c.Nodes(nodes[:])
	if nodes[0].PathTelemetry.RouteOutcome.Status != pathtelemetry.RouteWithdrawn {
		t.Fatal("withdraw acknowledgment missing")
	}
}
