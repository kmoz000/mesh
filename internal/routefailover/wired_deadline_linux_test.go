//go:build linux

package routefailover

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWiredDeadlineColdJitterAndIntermittent(t *testing.T) {
	const cadence = 250 * time.Millisecond
	var w wiredProbeTiming
	var history serviceProbeWindow
	success := func(ms int) {
		w.observe(serviceDialResult{ok: true, handshake: time.Duration(ms) * time.Millisecond}, w.budget(cadence), &history)
	}
	for _, ms := range []int{3, 5, 22, 4, 1, 3, 4, 2} {
		if w.budget(cadence) != serviceDialTimeout {
			t.Fatal("shortened cold budget")
		}
		success(ms)
	}
	if got := w.budget(cadence); got != 88*time.Millisecond {
		t.Fatalf("jitter budget %v", got)
	}
	for i := 0; i < 2; i++ {
		w.observe(serviceDialResult{timeout: true}, w.budget(cadence), &history)
	}
	if history.failures != 0 {
		t.Fatal("abbreviated timeouts counted as ordinary failures")
	}
	success(2)
	if history.samples != 1 || history.failures != 0 || w.budget(cadence) != serviceDialTimeout {
		t.Fatalf("mixed evidence survived: %+v", history)
	}
	for _, ok := range []bool{false, false, true, false, false} {
		if w.budget(cadence) != serviceDialTimeout {
			t.Fatal("intermittent path shortened")
		}
		w.observe(serviceDialResult{ok: ok, handshake: time.Millisecond}, serviceDialTimeout, &history)
	}
	if !history.intermittent() || history.outage() {
		t.Fatalf("lost four-of-six policy: %+v", history)
	}
}

func TestWiredDeadlineOutageAndLatencyJump(t *testing.T) {
	for _, tc := range []struct {
		name        string
		slowHealthy bool
	}{{"outage", false}, {"slower service", true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, ops := testAnnouncingManager(t, initialOps())
				p := testServicePolicy()
				primary := netip.MustParsePrefix(m.cfg.Address).Addr()
				const interval = 250 * time.Millisecond
				const slow = 180 * time.Millisecond
				var budgets []time.Duration
				var fullCalls []string
				var vetoFinished time.Time
				stop := errors.New("enough samples")
				timed := func(_ context.Context, iface string, src netip.Addr, dst netip.AddrPort, budget time.Duration) (serviceDialResult, error) {
					if iface != m.cfg.MLO || src != primary || dst != p.Endpoint {
						t.Fatal("abbreviated non-primary service check")
					}
					budgets = append(budgets, budget)
					n := len(budgets)
					rtt := 3 * time.Millisecond
					switch {
					case n <= 8:
						if budget != serviceDialTimeout {
							t.Fatalf("cold probe %d had budget %v", n, budget)
						}
					case n <= 11:
						if budget != interval/4 {
							t.Fatalf("warm probe %d had budget %v", n, budget)
						}
						if n == 10 && !tc.slowHealthy {
							// A refusal between two abbreviated timeouts is
							// still a consecutive miss on this primary.
							return serviceDialResult{}, nil
						}
						time.Sleep(budget)
						return serviceDialResult{timeout: true}, nil
					case !tc.slowHealthy:
						t.Fatal("unexpected retry before moving")
					case n <= 22:
						if budget != serviceDialTimeout {
							t.Fatalf("abbreviated probe %d after RTT jump", n)
						}
						if n == 12 && time.Since(vetoFinished) < interval {
							t.Fatal("immediate reprobe after slow veto")
						}
						rtt = slow
					case n <= 30:
						if budget != serviceDialTimeout {
							t.Fatal("forgot slow RTT too soon")
						}
					default:
						if budget != interval/4 {
							t.Fatal("did not relearn faster RTT")
						}
						return serviceDialResult{}, stop
					}
					time.Sleep(rtt)
					return serviceDialResult{ok: true, handshake: rtt}, nil
				}
				full := func(_ context.Context, iface string, src netip.Addr, dst netip.AddrPort) (bool, error) {
					if dst != p.Endpoint {
						t.Fatal("changed endpoint")
					}
					fullCalls = append(fullCalls, iface+"/"+src.String())
					if len(fullCalls) == 4 {
						if iface != m.cfg.MLO || src != primary || len(budgets) != 11 {
							t.Fatal("missing final primary veto")
						}
						if tc.slowHealthy {
							time.Sleep(slow)
							vetoFinished = time.Now()
							return true, nil
						}
						time.Sleep(serviceDialTimeout)
						return false, nil
					}
					return true, nil
				}
				var log bytes.Buffer
				err := m.recoverServiceWithBaseline(context.Background(), p.StandbySource, p.Endpoint, &log, full, func(context.Context, Config) error { return nil }, interval, "verified", false, timed)
				want := []string{m.cfg.MLO + "/" + primary.String(), m.cfg.Single + "/" + p.StandbySource.String(), m.cfg.Single + "/" + p.StandbySource.String(), m.cfg.MLO + "/" + primary.String()}
				if tc.slowHealthy {
					if !errors.Is(err, stop) || len(ops.announced) != 0 || m.owned(m.cfg.MLO) != nil || strings.Count(log.String(), "primary_service_recovered_before_move") != 1 {
						t.Fatalf("slow primary: %v, %s", err, &log)
					}
				} else {
					want = append(want, m.cfg.Single+"/"+primary.String())
					if err != nil || len(ops.announced) != 1 || m.owned(m.cfg.Single) != nil {
						t.Fatalf("outage: %v, %s", err, &log)
					}
				}
				if strings.Count(log.String(), "wired_primary_probe_streak_unconfirmed") != 1 || strings.Contains(log.String(), "primary_service_failed_three_times") {
					t.Fatalf("unexpected provisional events: %s", &log)
				}
				if !reflect.DeepEqual(fullCalls, want) {
					t.Fatalf("full checks %v want %v", fullCalls, want)
				}
			})
		})
	}
}
