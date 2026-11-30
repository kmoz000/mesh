package routedclient

import (
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type testController struct {
	n      controller.Node
	issued []wmproto.RouteDirective
	fail   bool
}

func (c *testController) Nodes(dst []controller.Node) int { dst[0] = c.n; return 1 }
func (c *testController) ArmRouteDirective(_ wmproto.NodeID, _ wmproto.BootID, _ uint64,
	d wmproto.RouteDirective, _ controller.RootRouteReadback, _ time.Time) error {
	if c.fail {
		return ErrTransaction
	}
	c.issued = append(c.issued, d)
	return nil
}
func (c *testController) ResolveRouteDirective(_ wmproto.NodeID, _ controller.RouteWithdrawalReadback, _ time.Time) error {
	return nil
}

type testRootProof struct {
	e    Evidence
	r    controller.RootRouteReadback
	fail bool
	ops  *memoryOps
}

func (p *testRootProof) Read(time.Time) (Evidence, controller.RootRouteReadback, error) {
	if p.fail {
		return Evidence{}, controller.RootRouteReadback{}, ErrTransaction
	}
	r := p.r
	if p.ops != nil {
		r.RootHalfPrepared = p.ops.states[ReturnRoute] == Owned
	}
	return p.e, r, nil
}

func TestCoordinatorTwoNodeSequenceAndRestartCleanup(t *testing.T) {
	m, ops, store, now, e := newLifecycleTest(t, Root)
	r, d := routeFixture(t, now, e)
	id := wmproto.NodeID{1}
	ctrl := &testController{n: controller.Node{ID: id, Boot: wmproto.BootID{2}, Sequence: 10,
		HasPathTelemetry: true, LastReport: now}}
	ctrl.n.PathTelemetry.ClientRoute = r
	proof := &testRootProof{e: e, r: controller.RootRouteReadback{ObservedAt: now, Prefix: d.ClientPrefix,
		RootDHCPExcludes: true, NoForeignReturnRoute: true, BackhaulPeerVerified: true, Forwarding: true}, ops: ops}
	guard, probe := &testGuard{}, &testProbe{}
	c, err := NewCoordinator(ctrl, m, proof, guard, probe, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if err := c.Begin(d, now); err != nil || len(ctrl.issued) != 1 || len(ops.adds) != 0 {
		t.Fatalf("prepare mutated root: %v", err)
	}
	if err := c.Monitor(now); err != nil || len(ops.adds) != 0 {
		t.Fatalf("prepare monitor mutated root: %v", err)
	}
	ctrl.n.Sequence++
	ctrl.n.PathTelemetry.RouteOutcome = outcome(d, pathtelemetry.RoutePrepared)
	if active, err := c.Advance(now); err != nil || active || len(ops.adds) != 1 || !store.has || !guard.armed || ctrl.issued[1].Phase != wmproto.RouteCommit {
		t.Fatalf("root prepare/commit gate: active=%v err=%v", active, err)
	}
	d.Phase = wmproto.RouteCommit
	ctrl.n.Sequence++
	ctrl.n.PathTelemetry.RouteOutcome = outcome(d, pathtelemetry.RouteCommitted)
	if active, err := c.Advance(now); err != nil || !active || probe.calls != 1 {
		t.Fatalf("commit probe: %v %v", active, err)
	}
	if err := c.Withdraw(now); err != nil || store.has || guard.armed || ctrl.issued[2].Phase != wmproto.RouteWithdraw {
		t.Fatalf("withdraw: %v", err)
	}
	if err := c.Resolve(controller.RouteWithdrawalReadback{}, now); err != nil {
		t.Fatal(err)
	}
	// Restart removes an orphan created after a power cut before new commands.
	if err := m.Reconcile(now, e); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil || store.has || ops.states[ReturnRoute] != Absent {
		t.Fatalf("restart cleanup: %v", err)
	}
}

func TestCoordinatorMissingProofAndDriftWithdraw(t *testing.T) {
	m, ops, store, now, e := newLifecycleTest(t, Root)
	r, d := routeFixture(t, now, e)
	id := wmproto.NodeID{1}
	ctrl := &testController{n: controller.Node{ID: id, Boot: wmproto.BootID{2}, Sequence: 10, HasPathTelemetry: true, LastReport: now}}
	ctrl.n.PathTelemetry.ClientRoute = r
	proof := &testRootProof{e: e, r: controller.RootRouteReadback{ObservedAt: now, Prefix: d.ClientPrefix,
		RootDHCPExcludes: true, NoForeignReturnRoute: true, BackhaulPeerVerified: true, Forwarding: true}, ops: ops}
	guard := &testGuard{}
	c, _ := NewCoordinator(ctrl, m, proof, guard, &testProbe{}, id)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	proof.r.RootDHCPExcludes = false
	if err := c.Begin(d, now); !errors.Is(err, ErrTransaction) || len(ctrl.issued) != 0 {
		t.Fatal("armed without independent DHCP exclusion")
	}
	proof.r.RootDHCPExcludes = true
	if err := c.Begin(d, now); err != nil {
		t.Fatal(err)
	}
	ctrl.n.PathTelemetry.RouteOutcome = outcome(d, pathtelemetry.RoutePrepared)
	if _, err := c.Advance(now); err != nil {
		t.Fatal(err)
	}
	proof.e.RelayDHCPAuthorityVerified = false
	if err := c.Monitor(now); err == nil || store.has || guard.armed || ops.states[ReturnRoute] != Absent {
		t.Fatalf("drift not withdrawn: %v", err)
	}
	if len(ctrl.issued) != 3 || ctrl.issued[2].Phase != wmproto.RouteWithdraw {
		t.Fatal("drift did not queue authenticated remote withdrawal")
	}
}
