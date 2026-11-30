//go:build linux

package routefailover

import (
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestStandbyDefaultNeedsRetainedSourceAndGateway(t *testing.T) {
	retained := []netip.Prefix{netip.MustParsePrefix("198.18.82.2/30")}
	for route, want := range map[string]bool{
		"default via 198.18.82.1 metric 100":                                                true,
		"default via 198.18.82.1 dev sta0 table main proto dhcp src 198.18.82.2 metric 100": true,
		"default via 198.18.80.1 metric 100":                                                false,
		"default via 198.18.82.1 src 198.18.80.2":                                           false,
		"default via 198.18.82.2":                                                           false,
		"default via 198.18.82.1 table 101":                                                 false,
		"default via 198.18.82.1 dev wlan1":                                                 false,
		"default via 198.18.82.1 onlink":                                                    false,
		"default via 198.18.82.1 metric 2 metric 3":                                         false,
		"default nexthop via 198.18.82.1 dev sta0":                                          false,
	} {
		if got := independentDefault(strings.Fields(route), "sta0", retained); got != want {
			t.Errorf("%s: got %v", route, got)
		}
	}
}

type withdrawnTestOps struct {
	*fakeOps
	race bool
}

func (f *withdrawnTestOps) AddHost(_ string, r Route) error {
	if f.race {
		f.hostRoutes = []Route{r} // a foreign writer wins the identical tuple
		return errors.New("file exists")
	}
	if len(f.hostRoutes) > 0 {
		return errors.New("file exists")
	}
	f.hostRoutes = []Route{r}
	return nil
}
func (f *withdrawnTestOps) DeleteHost(_ string, r Route) error {
	if len(f.hostRoutes) != 1 || f.hostRoutes[0] != r {
		return errors.New("ownership changed")
	}
	f.hostRoutes = nil
	return nil
}
func TestWithdrawnWiredMovePreservesCapturedState(t *testing.T) {
	for _, race := range []bool{false, true} {
		f := &withdrawnTestOps{fakeOps: hostInitialOps(), race: race}
		cfg := hostManager(t, f.fakeOps).Config()
		cfg.WiredPrimary = true
		m, err := New(cfg, f)
		if err != nil {
			t.Fatal(err)
		}
		f.hostRoutes = nil
		if _, err = m.reconcile(cfg.Single, true); err == nil || len(f.log) != 0 {
			t.Fatal("adopted partial cold state")
		}
		f.hostRoutes = []Route{{Device: cfg.MLO, Gateway: cfg.Gateway, Metric: cfg.Metric}}
		if _, err = m.InspectOwner(); err != nil {
			t.Fatal(err)
		}
		f.hostRoutes = nil
		_, err = m.reconcile(cfg.Single, true)
		if race {
			if !errors.Is(err, errLostHostOwnership) || m.Selected() != "" || len(f.hostRoutes) != 1 || f.hostRoutes[0].Device != cfg.Single {
				t.Fatalf("foreign route overwritten/adopted: %+v %v", f.hostRoutes, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = m.rollbackWithdrawnWired(); err != nil {
			t.Fatal(err)
		}
		if len(f.hostRoutes) != 0 || !f.addr[cfg.MLO] || f.addr[cfg.Single] || m.Selected() != cfg.MLO || !reflect.DeepEqual(f.routes, hostInitialOps().routes) {
			t.Fatalf("address-only rollback failed: %+v", f)
		}
	}
}
