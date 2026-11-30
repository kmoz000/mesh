//go:build linux

package routefailover

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"testing"
	"time"
)

func TestServiceFallbackRequiresProbableOutageAndSameLiveStandby(t *testing.T) {
	standby := netip.MustParseAddr("10.98.99.2")
	target := netip.MustParseAddrPort("10.98.98.1:8080")
	for _, tc := range []struct {
		name                 string
		postErr, badBaseline bool
	}{
		{"verified", false, false}, {"rollback", true, false}, {"standby-unavailable", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := initialOps()
			m := testManager(t, f)
			var calls int
			check := func(_ context.Context, dev string, src netip.Addr, peer netip.AddrPort) (bool, error) {
				calls++
				if peer != target {
					t.Fatal("wrong endpoint")
				}
				switch calls {
				case 1:
					return dev == m.cfg.MLO, nil
				case 2:
					return dev == m.cfg.Single && src == standby && !tc.badBaseline, nil
				case 3, 4, 6, 7, 8, 10:
					if len(f.log) != 0 {
						t.Fatal("mutated without 3 consecutive failures")
					}
					return false, nil
				case 5:
					return true, nil // clears two earlier failures
				case 9:
					if dev != m.cfg.Single || src != standby {
						t.Fatal("standby not independently verified")
					}
					return true, nil
				default:
					if dev != m.cfg.Single || src.String() != "10.98.98.2" {
						t.Fatal("postmove probe source or device changed")
					}
					if tc.postErr {
						return false, errors.New("probe route mismatch")
					}
					return true, nil
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := m.recoverService(ctx, standby, target, io.Discard, check, func(context.Context, Config) error { return nil }, time.Millisecond, "service_verified_on_disjoint_fallback")
			if tc.badBaseline {
				if err == nil || len(f.log) != 0 {
					t.Fatalf("mutated despite missing standby: %v %v", err, f.log)
				}
				return
			}
			if tc.postErr {
				if err == nil || m.owned(m.cfg.MLO) != nil {
					t.Fatalf("rollback %v %v", err, f.log)
				}
				return
			}
			if err != nil || m.owned(m.cfg.Single) != nil {
				t.Fatalf("recovery %v %v", err, f.log)
			}
		})
	}
}

func TestLinuxManagersExcludeCompetingRouteOwner(t *testing.T) {
	cfg := Config{MLO: "mld0", Single: "sta0", Address: "198.18.20.2/30", Gateway: "198.18.20.1"}
	a, err := NewLinuxOwner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := NewLinuxOwner(cfg); err == nil {
		second.Close()
		t.Fatal("second route owner admitted")
	}
	a.Close()
	b, err := NewLinuxOwner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
}

func TestServiceFallbackLeavesHealthyPrimaryAlone(t *testing.T) {
	f := initialOps()
	m := testManager(t, f)
	standby := netip.MustParseAddr("10.98.99.2")
	target := netip.MustParseAddrPort("10.98.98.1:8080")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := m.recoverService(ctx, standby, target, io.Discard,
		func(context.Context, string, netip.Addr, netip.AddrPort) (bool, error) { return true, nil },
		func(context.Context, Config) error { return nil }, time.Millisecond, "service_verified_on_same_phy_fallback")
	if !errors.Is(err, context.DeadlineExceeded) || len(f.log) != 0 || m.owned(m.cfg.MLO) != nil {
		t.Fatalf("healthy primary moved or ownership changed: err=%v operations=%v", err, f.log)
	}
}

func TestServiceFallbackRecoversThenFailsDurablyInSameRun(t *testing.T) {
	f := initialOps()
	m := testManager(t, f)
	standby := netip.MustParseAddr("10.98.99.2")
	target := netip.MustParseAddrPort("10.98.98.1:8080")
	var checks, associations int
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := m.recoverService(ctx, standby, target, io.Discard,
		func(_ context.Context, dev string, _ netip.Addr, _ netip.AddrPort) (bool, error) {
			checks++
			switch checks {
			case 1, 2:
				return true, nil // both paths pass baseline
			case 3, 4, 5, 8, 9, 10:
				if len(f.log) != 0 {
					t.Fatal("mutated before durable primary loss")
				}
				return false, nil
			case 6, 11:
				return dev == m.cfg.Single, nil // live standby
			case 7:
				if len(f.log) != 0 {
					t.Fatal("moved when primary recovered")
				}
				return dev == m.cfg.MLO, nil // transient primary recovery
			case 12:
				return false, nil // durable failure at pre-move recheck
			default:
				return dev == m.cfg.Single, nil // post-move service
			}
		},
		func(context.Context, Config) error {
			associations++
			return nil
		}, time.Millisecond, "service_verified_on_same_phy_fallback")
	if err != nil || associations != 2 || checks < 13 || m.owned(m.cfg.Single) != nil {
		t.Fatalf("transient recovery or durable failure mishandled: err=%v associations=%d checks=%d operations=%v", err, associations, checks, f.log)
	}
}
