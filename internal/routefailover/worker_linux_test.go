//go:build linux

package routefailover

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func testServicePolicy() ServicePolicy {
	return ServicePolicy{
		StandbySource: netip.MustParseAddr("10.98.99.2"),
		Endpoint:      netip.MustParseAddrPort("10.98.98.1:8080"),
	}
}

func fallbackOps() *fakeOps {
	return &fakeOps{addr: map[string]bool{"wmbhsta0": true},
		routes: []Route{{Gateway: "10.98.98.1", Device: "wmbhsta0", Metric: 100}}}
}

func TestInspectOwnerAdoptsOnlyCompleteRoute(t *testing.T) {
	f := fallbackOps()
	m := testManager(t, f)
	owner, err := m.InspectOwner()
	if err != nil || owner != "wmbhsta0" || m.Selected() != owner || len(f.log) != 0 {
		t.Fatalf("restart did not hold fallback: owner=%q selected=%q err=%v log=%v", owner, m.Selected(), err, f.log)
	}
	f.routes[0].Device = "wmbhmld0"
	if _, err := m.InspectOwner(); err == nil || len(f.log) != 0 {
		t.Fatalf("accepted partial state or mutated it: %v", f.log)
	}
}

func TestColdPrimaryServiceLossRecoversWithoutHealthyBaseline(t *testing.T) {
	f := initialOps()
	m := testManager(t, f)
	p := testServicePolicy()
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	checks := 0
	err := m.recoverServiceWithBaseline(ctx, p.StandbySource, p.Endpoint, &out,
		func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
			checks++
			if dev == m.cfg.MLO {
				return false, nil // cold boot into an already broken associated MLD
			}
			if dev == m.cfg.Single && src == p.StandbySource {
				return true, nil
			}
			return dev == m.cfg.Single && src.String() == "10.98.98.2", nil
		}, func(context.Context, Config) error { return nil }, time.Millisecond, "verified_fallback", false)
	if err != nil || checks < 6 || m.owned(m.cfg.Single) != nil ||
		!strings.Contains(out.String(), "standby_baseline_verified_primary_failed") ||
		!strings.Contains(out.String(), "verified_fallback") {
		t.Fatalf("cold recovery failed: checks=%d err=%v log=%v out=%s", checks, err, f.log, out.String())
	}
}

func TestServiceWorkerHoldsAdoptedFallbackAcrossTicks(t *testing.T) {
	f := fallbackOps()
	m := testManager(t, f)
	p := testServicePolicy() // no primary return source: fallback is held
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := m.runService(ctx, p, &bytes.Buffer{},
		func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
			return dev == m.cfg.Single && src.String() == "10.98.98.2", nil
		}, func(context.Context, Config) error { return nil },
		func(context.Context, Config) error { return nil }, "fallback", time.Millisecond, time.Millisecond, time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || len(f.log) != 0 || m.Selected() != m.cfg.Single {
		t.Fatalf("fallback was not held: err=%v log=%v selected=%q", err, f.log, m.Selected())
	}
}

func TestVerifiedReturnAndFailedPostMoveRollback(t *testing.T) {
	for _, postOK := range []bool{true, false} {
		t.Run(map[bool]string{true: "return", false: "rollback"}[postOK], func(t *testing.T) {
			f := fallbackOps()
			f.ownersByHost = map[string][]string{"10.98.99.3": {"wmbhmld0"}}
			m := testManager(t, f)
			var out bytes.Buffer
			source := netip.MustParseAddr("10.98.99.3")
			err := m.returnService(context.Background(), source, netip.MustParseAddrPort("10.98.98.1:8080"),
				func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
					if src == source {
						return dev == m.cfg.MLO, nil
					}
					if dev == m.cfg.MLO {
						return postOK, nil
					}
					return true, nil // recovered fallback service
				}, func(context.Context, Config) error { return nil }, &out)
			if postOK {
				if err != nil || m.owned(m.cfg.MLO) != nil || !strings.Contains(out.String(), "primary_service_verified_after_return") {
					t.Fatalf("verified return failed: err=%v log=%v out=%s", err, f.log, out.String())
				}
			} else if err == nil || m.owned(m.cfg.Single) != nil || f.addr[m.cfg.MLO] {
				t.Fatalf("post-move failure did not safely restore fallback: err=%v log=%v addr=%v", err, f.log, f.addr)
			}
		})
	}
}
