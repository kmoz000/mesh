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
				case 3, 4, 6, 7, 8:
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
			err := m.recoverService(ctx, standby, target, io.Discard, check, func(context.Context, Config) error { return nil }, time.Millisecond)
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
