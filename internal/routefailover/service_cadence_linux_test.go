//go:build linux && go1.25

package routefailover

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"
)

func TestServiceProbesUseStartToStartCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testManager(t, initialOps())
		p := testServicePolicy()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		const interval = 250 * time.Millisecond
		// Exclude the baseline and make the first scheduled TCP probe time out.
		// The next succeeds immediately, so a complete interval must follow it.
		var starts []time.Time
		baseline := true
		check := func(_ context.Context, dev string, _ netip.Addr, _ netip.AddrPort) (bool, error) {
			if dev == m.cfg.Single {
				return true, nil
			}
			if baseline {
				baseline = false
				return true, nil
			}
			starts = append(starts, time.Now())
			switch len(starts) {
			case 1:
				time.Sleep(400 * time.Millisecond)
				return false, nil
			case 3:
				cancel()
			}
			return true, nil
		}
		err := m.recoverService(ctx, p.StandbySource, p.Endpoint, io.Discard, check,
			func(context.Context, Config) error { return nil }, interval, "fallback")
		if !errors.Is(err, context.Canceled) || len(starts) != 3 {
			t.Fatalf("unexpected stop: probes=%d err=%v", len(starts), err)
		}
		if slow, fast := starts[1].Sub(starts[0]), starts[2].Sub(starts[1]); slow != 400*time.Millisecond || fast != interval {
			t.Fatalf("unexpected probe spacing: slow=%s fast=%s", slow, fast)
		}
	})
}

func TestSelectedFallbackOutageNeedsThreeCleanMissesAndVerifiedPrimary(t *testing.T) {
	for _, primaryOK := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			p := testServicePolicy()
			p.PrimarySource = netip.MustParseAddr("10.98.99.3")
			f := fallbackOps()
			f.ownersByHost = map[string][]string{p.PrimarySource.String(): {"wmbhmld0"}}
			m := testManager(t, f)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			standbyChecks, primaryChecks := 0, 0
			check := func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
				if dev == m.cfg.Single {
					standbyChecks++
					if standbyChecks == 3 {
						return false, errors.New("invalid route")
					}
					return false, nil
				}
				if standbyChecks < 6 {
					t.Fatalf("route error counted as clean forwarding loss after %d checks", standbyChecks)
				}
				if src == p.PrimarySource {
					primaryChecks++
				} else if primaryChecks < 3 {
					t.Fatal("service moved without three independent primary successes")
				} else {
					cancel()
				}
				return primaryOK, nil
			}
			verify := func(context.Context, Config) error { return nil }
			err := m.runServiceWithRepair(ctx, p, io.Discard, check, verify, verify,
				func(context.Context) (bool, string, error) {
					t.Fatal("radio repair attempted with unavailable standby")
					return false, "", nil
				}, "fallback", time.Millisecond, 100*time.Millisecond, time.Minute)
			want := m.cfg.Single
			if primaryOK {
				want = m.cfg.MLO
			}
			if err == nil || primaryChecks == 0 || m.owned(want) != nil {
				t.Fatalf("primary available=%v probes=%d err=%v wanted owner=%s", primaryOK, primaryChecks, err, want)
			}
		})
	}
}

func TestDetachedStandbyCanReturnOnlyToVerifiedPrimary(t *testing.T) {
	for _, tc := range []struct {
		name            string
		standby, target error
		wantMove        bool
	}{
		{"pinned standby disconnected", errStandbyDetached, errStandbyDetached, true},
		{"standby identity changed", errors.New("replaced station"), errStandbyDetached, false},
		{"primary identity changed", errStandbyDetached, errors.New("wrong primary"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := testServicePolicy()
				p.PrimarySource = netip.MustParseAddr("10.98.99.3")
				f := fallbackOps()
				f.ownersByHost = map[string][]string{p.PrimarySource.String(): {"wmbhmld0"}}
				m := testManager(t, f)
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				checks, primaryProbes := 0, 0
				check := func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
					if dev == m.cfg.Single || checks < 3 || !tc.wantMove {
						t.Fatalf("unexpected dial on %s after %d standby checks", dev, checks)
					}
					if src == p.PrimarySource {
						primaryProbes++
					} else {
						if primaryProbes < 3 {
							t.Fatal("route moved without independent return-source verification")
						}
						cancel()
					}
					return true, nil
				}
				target := func(context.Context, Config) error { return tc.target }
				standby := func(context.Context, Config) error { checks++; return tc.standby }
				repair := func(context.Context) (bool, string, error) {
					t.Fatal("radio repair attempted with a detached standby")
					return false, "", nil
				}
				err := m.runServiceWithRepair(ctx, p, io.Discard, check, target, standby, repair, "fallback",
					time.Millisecond, 100*time.Millisecond, time.Minute)
				if err == nil || (m.owned(m.cfg.MLO) == nil) != tc.wantMove {
					t.Fatalf("unexpected route outcome: wantMove=%v err=%v", tc.wantMove, err)
				}
			})
		})
	}
}

func TestWiredReturnChecksAtHoldDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := hostInitialOps()
		m := hostManager(t, f)
		m.cfg.WiredPrimary = true
		p := testServicePolicy()
		p.Endpoint = netip.MustParseAddrPort("198.18.20.1:8080")
		p.WiredPrimary = true
		p.PrimarySource = netip.MustParseAddr("10.98.99.3")
		f.ownersByHost = map[string][]string{p.PrimarySource.String(): {m.cfg.MLO}}
		if _, err := m.Reconcile(m.cfg.Single); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		start := time.Now()
		var primaryChecks []time.Duration
		check := func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
			if dev == m.cfg.MLO {
				if src == p.PrimarySource {
					primaryChecks = append(primaryChecks, time.Since(start))
				} else {
					cancel()
				}
			}
			return true, nil
		}
		verify := func(context.Context, Config) error { return nil }
		m.runService(ctx, p, io.Discard, check, verify, verify, "fallback", 250*time.Millisecond, 2*time.Second, 5*time.Second)
		if len(primaryChecks) != 3 || primaryChecks[0] != 5*time.Second || primaryChecks[2] != 5500*time.Millisecond || m.owned(m.cfg.MLO) != nil {
			t.Fatalf("independent checks %v, selected %s", primaryChecks, m.Selected())
		}
	})
}

func TestStaleWiredLossHintPreservesProbeSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The configured fake interface has no live carrier-down receipt.
		m := testManager(t, initialOps())
		m.wiredLoss = make(chan struct{}, 1)
		p := testServicePolicy()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()
		const interval = 250 * time.Millisecond
		go func() {
			time.Sleep(interval / 5)
			m.NotifyWiredLoss()
			m.NotifyWiredLoss()
		}()
		calls := 0
		healthy := func(context.Context, string, netip.Addr, netip.AddrPort) (bool, error) { calls++; return true, nil }
		timed := func(ctx context.Context, iface string, source netip.Addr, endpoint netip.AddrPort, budget time.Duration) (serviceDialResult, error) {
			if got := time.Since(start); got != interval {
				t.Errorf("first normal probe at %s; want %s", got, interval)
			}
			cancel()
			return serviceDialResult{ok: true}, nil
		}
		err := m.recoverServiceWithBaseline(ctx, p.StandbySource, p.Endpoint, io.Discard, healthy, func(context.Context, Config) error { return nil }, interval, "fallback", false, timed)
		if !errors.Is(err, context.Canceled) || calls != 2 || m.owned(m.cfg.MLO) != nil {
			t.Fatalf("unexpected service transition: %v, calls %d", err, calls)
		}
	})
}
