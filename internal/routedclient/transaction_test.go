package routedclient

import (
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type testProof struct {
	e    Evidence
	r    pathtelemetry.ClientRoute
	fail bool
}

func (p *testProof) Read(time.Time) (Evidence, pathtelemetry.ClientRoute, error) {
	if p.fail {
		return Evidence{}, pathtelemetry.ClientRoute{}, errors.New("readback unavailable")
	}
	return p.e, p.r, nil
}

type testGuard struct {
	armed                 bool
	fail                  bool
	arms, renews, disarms int
}

func (g *testGuard) Arm(Plan, time.Duration) error {
	if g.fail {
		return ErrTransaction
	}
	g.armed = true
	g.arms++
	return nil
}
func (g *testGuard) Renew(Plan, time.Duration) error {
	if !g.armed || g.fail {
		return ErrTransaction
	}
	g.renews++
	return nil
}
func (g *testGuard) Disarm() error { g.armed = false; g.disarms++; return nil }

type testProbe struct {
	calls int
	fail  bool
}
type staleExtras struct{ route pathtelemetry.ClientRoute }

func (s staleExtras) Snapshot(time.Time) (pathtelemetry.Extras, bool) {
	return pathtelemetry.Extras{ClientRoute: s.route}, true
}

func (p *testProbe) Bidirectional(Plan) error {
	p.calls++
	if p.fail {
		return ErrTransaction
	}
	return nil
}

func routeFixture(t *testing.T, now time.Time, e Evidence) (pathtelemetry.ClientRoute, wmproto.RouteDirective) {
	t.Helper()
	r := pathtelemetry.ClientRoute{Present: true, Prefix: e.RelayLAN, Gateway: e.RelayGateway,
		BackhaulIP: e.RelayBackhaul, ClientIf: e.RelayClientIf, BackhaulIf: e.RelayBackhaulIf,
		ParentBSSID: [6]byte{2, 3, 4, 5, 6, 7}, DHCPGeneration: 2, LeaseGeneration: 3,
		AgeMS: 100, Flags: pathtelemetry.RequiredClientRouteFlags}
	h, err := pathtelemetry.ClientRouteDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	return r, wmproto.RouteDirective{ID: 7, Phase: wmproto.RoutePrepare, ClientPrefix: r.Prefix,
		ClientGateway: r.Gateway, DHCPGeneration: r.DHCPGeneration, LeaseGeneration: r.LeaseGeneration,
		PlanHash: h, TrialSeconds: 5}
}

func TestRelayWorkerPrepareCommitIdempotenceAndDrift(t *testing.T) {
	m, ops, store, now, e := newLifecycleTest(t, Relay)
	r, d := routeFixture(t, now, e)
	p, g, probe := &testProof{e: e, r: r}, &testGuard{}, &testProbe{}
	w, err := NewRelayWorker(m, p, g, probe)
	if err != nil {
		t.Fatal(err)
	}
	if w.Queue(d) {
		t.Fatal("accepted before startup cleanup")
	}
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	w.process(d, now)
	if w.Snapshot().Status != pathtelemetry.RoutePrepared || !store.has || !g.armed || len(ops.adds) != 2 {
		t.Fatalf("prepare failed: %+v %+v", w.Snapshot(), ops)
	}
	w.process(d, now)
	if len(ops.adds) != 2 || g.arms != 1 {
		t.Fatal("duplicate prepare mutated")
	}
	d.Phase = wmproto.RouteCommit
	w.process(d, now)
	if w.Snapshot().Status != pathtelemetry.RouteCommitted || probe.calls != 1 {
		t.Fatal("commit lacked source-bound probe")
	}
	w.process(d, now)
	if probe.calls != 1 {
		t.Fatal("duplicate commit probed again")
	}
	p.e.RelayDHCPAuthorityVerified = false
	w.monitor(now)
	if w.Snapshot().Status != pathtelemetry.RouteRejected || store.has || g.armed || len(ops.dels) != 2 {
		t.Fatalf("drift not withdrawn: %+v %+v", w.Snapshot(), ops)
	}
}

func TestRelayWorkerRestartCleanupAndFailClosedProof(t *testing.T) {
	m, ops, store, now, e := newLifecycleTest(t, Relay)
	r, d := routeFixture(t, now, e)
	if err := m.Reconcile(now, e); err != nil {
		t.Fatal(err)
	}
	w, err := NewRelayWorker(m, &testProof{e: e, r: r, fail: true}, &testGuard{}, &testProbe{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(); err != nil || store.has || len(ops.dels) != 2 {
		t.Fatalf("orphan cleanup: %v", err)
	}
	w.process(d, now)
	if w.Snapshot().Status != pathtelemetry.RouteRejected || len(ops.adds) != 2 || store.has {
		t.Fatal("mutated without independent proof")
	}
	if _, err := NewRelayWorker(m, &testProof{}, nil, &testProbe{}); !errors.Is(err, ErrTransaction) {
		t.Fatal("accepted missing watchdog")
	}
}

func TestRelayWorkerGuardAndProbeFailureRollBack(t *testing.T) {
	for _, fail := range []string{"guard", "probe"} {
		t.Run(fail, func(t *testing.T) {
			m, ops, store, now, e := newLifecycleTest(t, Relay)
			r, d := routeFixture(t, now, e)
			g, p := &testGuard{fail: fail == "guard"}, &testProbe{fail: fail == "probe"}
			w, _ := NewRelayWorker(m, &testProof{e: e, r: r}, g, p)
			if err := w.Start(); err != nil {
				t.Fatal(err)
			}
			w.process(d, now)
			if fail == "probe" {
				d.Phase = wmproto.RouteCommit
				w.process(d, now)
			}
			if fail == "guard" && len(ops.adds) != 0 {
				t.Fatal("guard failure mutated")
			}
			if w.Snapshot().Status != pathtelemetry.RouteRejected || store.has || g.armed {
				t.Fatalf("rollback failed: %+v", w.Snapshot())
			}
		})
	}
}

func TestRelayWorkerDeadlineAndReportCache(t *testing.T) {
	m, ops, store, now, e := newLifecycleTest(t, Relay)
	r, d := routeFixture(t, now, e)
	p := &testProof{e: e, r: r}
	cache, err := NewRelayReportCache(staleExtras{route: r}, p, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Refresh(now); err != nil {
		t.Fatal(err)
	}
	x, _ := cache.Snapshot(now.Add(time.Second))
	if !x.ClientRoute.Present || x.ClientRoute.AgeMS != 1100 {
		t.Fatalf("cached proof age: %+v", x.ClientRoute)
	}
	x, _ = cache.Snapshot(now.Add(4 * time.Second))
	if x.ClientRoute.Present {
		t.Fatal("stale report claim retained")
	}
	w, _ := NewRelayWorker(m, p, &testGuard{}, &testProbe{})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	w.process(d, now)
	w.monitor(now.Add(6 * time.Second))
	if store.has || ops.states[OutboundRule] != Absent || w.Snapshot().Status != pathtelemetry.RouteRejected {
		t.Fatal("expired lease kept path")
	}
}
