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

func TestServiceHostRequiresExactProbeEndpoint(t *testing.T) {
	cfg := Config{Address: "10.98.98.2/30", ServiceHost: "10.98.98.1"}
	p := testServicePolicy()
	if err := p.Validate(cfg); err != nil {
		t.Fatalf("matching endpoint rejected: %v", err)
	}
	p.Endpoint = netip.MustParseAddrPort("198.18.20.1:8080")
	if err := p.Validate(cfg); err == nil {
		t.Fatal("mismatched service endpoint accepted")
	}
}

func TestOneShotRecoveryRequiresExactServiceHost(t *testing.T) {
	m := hostManager(t, hostInitialOps())
	called := false
	err := m.recoverServiceWithBaseline(context.Background(), netip.MustParseAddr("10.98.99.2"),
		netip.MustParseAddrPort("198.18.20.2:8080"), &bytes.Buffer{},
		func(context.Context, string, netip.Addr, netip.AddrPort) (bool, error) {
			called = true
			return true, nil
		},
		func(context.Context, Config) error { return nil }, time.Millisecond, "fallback", true, nil)
	if err == nil || called {
		t.Fatalf("one-shot recovery accepted mismatched endpoint: err=%v probed=%v", err, called)
	}
}

func fallbackOps() *fakeOps {
	return &fakeOps{addr: map[string]bool{"wmbhsta0": true},
		routes: []Route{{Gateway: "10.98.98.1", Device: "wmbhsta0", Metric: 100}}}
}

type announcingOps struct {
	*fakeOps
	announced []string
}

func (a *announcingOps) AnnounceAddress(iface, address string) error {
	a.announced = append(a.announced, iface+" "+address)
	return nil
}

func testAnnouncingManager(t *testing.T, f *fakeOps) (*Manager, *announcingOps) {
	t.Helper()
	a := &announcingOps{fakeOps: f}
	m, err := New(Config{MLO: "wmbhmld0", Single: "wmbhsta0", Address: "10.98.98.2/30", Gateway: "10.98.98.1", Metric: 100}, a)
	if err != nil {
		t.Fatal(err)
	}
	return m, a
}

func TestServiceMoveAnnouncesBeforeForwardingCheck(t *testing.T) {
	f := initialOps()
	m, a := testAnnouncingManager(t, f)
	p := testServicePolicy()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := m.recoverServiceWithBaseline(ctx, p.StandbySource, p.Endpoint, &bytes.Buffer{},
		func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
			if dev == m.cfg.MLO {
				return false, nil
			}
			if src == p.StandbySource {
				return true, nil
			}
			if len(a.announced) != 1 || a.announced[0] != "wmbhsta0 10.98.98.2/30" {
				t.Fatal("post-move forwarding checked before fallback address announcement")
			}
			return true, nil
		}, func(context.Context, Config) error { return nil }, time.Millisecond, "fallback", false, nil)
	if err != nil || len(a.announced) != 1 {
		t.Fatalf("fallback move did not announce once: err=%v announcements=%v", err, a.announced)
	}
}

func TestServiceReturnAnnouncesAndRollbackAnnounces(t *testing.T) {
	f := fallbackOps()
	f.ownersByHost = map[string][]string{"10.98.99.3": {"wmbhmld0"}}
	m, a := testAnnouncingManager(t, f)
	source := netip.MustParseAddr("10.98.99.3")
	err := m.returnService(context.Background(), source, netip.MustParseAddrPort("10.98.98.1:8080"),
		func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
			if src == source {
				return true, nil
			}
			if dev == m.cfg.MLO {
				if len(a.announced) != 1 || a.announced[0] != "wmbhmld0 10.98.98.2/30" {
					t.Fatal("primary forwarding checked before address announcement")
				}
				return false, nil
			}
			return true, nil
		}, func(context.Context, Config) error { return nil }, &bytes.Buffer{})
	if err == nil || m.owned(m.cfg.Single) != nil || len(a.announced) != 2 || a.announced[1] != "wmbhsta0 10.98.98.2/30" {
		t.Fatalf("return rollback did not announce both owners: err=%v announcements=%v", err, a.announced)
	}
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
		}, func(context.Context, Config) error { return nil }, time.Millisecond, "verified_fallback", false, nil)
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

func TestPrimaryRepairRequiresRepeatedCleanFailureAndHealthyFallback(t *testing.T) {
	for _, healthy := range []bool{true, false} {
		f := fallbackOps()
		f.ownersByHost = map[string][]string{"10.98.99.3": {"wmbhmld0"}}
		m := testManager(t, f)
		p := testServicePolicy()
		p.PrimarySource = netip.MustParseAddr("10.98.99.3")
		p.PrimaryRepair = &PrimaryRepairProof{ControlSocket: "/tmp/private/wmbhmld0", SSID: "sim-mlo", MLDAddress: "02:00:00:00:00:00"}
		primaryChecks, repairs := 0, 0
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		err := m.runServiceWithRepair(ctx, p, &bytes.Buffer{},
			func(_ context.Context, dev string, src netip.Addr, _ netip.AddrPort) (bool, error) {
				if dev == m.cfg.MLO {
					primaryChecks++
					return false, nil
				}
				return healthy && src.String() == "10.98.98.2", nil
			}, func(context.Context, Config) error { return nil },
			func(context.Context, Config) error { return nil },
			func(context.Context) (bool, string, error) { repairs++; return true, "02:00:00:31:81:61", nil },
			"fallback", time.Millisecond, time.Millisecond, 0)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || m.owned(m.cfg.Single) != nil || len(f.log) != 0 {
			t.Fatalf("fallback disturbed: healthy=%v err=%v log=%v", healthy, err, f.log)
		}
		if healthy && (primaryChecks < 3 || repairs != 1) || !healthy && repairs != 0 {
			t.Fatalf("repair eligibility wrong: healthy=%v checks=%d repairs=%d", healthy, primaryChecks, repairs)
		}
	}
}

func TestPrimaryRepairDoesNotTreatRouteErrorAsTCPFailure(t *testing.T) {
	f := fallbackOps()
	m := testManager(t, f)
	p := testServicePolicy()
	p.PrimarySource = netip.MustParseAddr("10.98.99.3")
	p.PrimaryRepair = &PrimaryRepairProof{ControlSocket: "/tmp/private/wmbhmld0", SSID: "sim-mlo", MLDAddress: "02:00:00:00:00:00"}
	repairs := 0
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := m.runServiceWithRepair(ctx, p, &bytes.Buffer{},
		func(_ context.Context, dev string, _ netip.Addr, _ netip.AddrPort) (bool, error) {
			if dev == m.cfg.MLO {
				return false, errors.New("unverified route")
			}
			return true, nil
		}, func(context.Context, Config) error { return nil },
		func(context.Context, Config) error { return nil },
		func(context.Context) (bool, string, error) { repairs++; return true, "02:00:00:31:81:61", nil },
		"fallback", time.Millisecond, time.Millisecond, 0)
	if !errors.Is(err, context.DeadlineExceeded) || repairs != 0 || m.owned(m.cfg.Single) != nil {
		t.Fatalf("route error caused repair or move: err=%v repairs=%d", err, repairs)
	}
}

func TestPrimaryRepairRefusesUnownedFallback(t *testing.T) {
	f := fallbackOps()
	f.routes[0].Device = "eth0"
	m := testManager(t, f)
	p := testServicePolicy()
	p.PrimarySource = netip.MustParseAddr("10.98.99.3")
	p.PrimaryRepair = &PrimaryRepairProof{ControlSocket: "/tmp/private/wmbhmld0", SSID: "sim-mlo", MLDAddress: "02:00:00:00:00:00"}
	repairs := 0
	err := m.runServiceWithRepair(context.Background(), p, &bytes.Buffer{},
		func(context.Context, string, netip.Addr, netip.AddrPort) (bool, error) { return false, nil },
		func(context.Context, Config) error { return nil }, func(context.Context, Config) error { return nil },
		func(context.Context) (bool, string, error) { repairs++; return true, "02:00:00:31:81:61", nil },
		"fallback", time.Millisecond, time.Millisecond, 0)
	if err == nil || repairs != 0 || len(f.log) != 0 {
		t.Fatalf("unowned fallback repaired or mutated: err=%v repairs=%d log=%v", err, repairs, f.log)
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

func TestWorkerRecoversDetachedPrimaryWithoutReturningToIt(t *testing.T) {
	for _, ready := range []bool{false, true} {
		f := initialOps()
		f.ownersByHost = map[string][]string{"10.98.99.3": {"wmbhmld0"}}
		m := testManager(t, f)
		p := testServicePolicy()
		p.PrimarySource = netip.MustParseAddr("10.98.99.3")
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		check := func(_ context.Context, dev string, _ netip.Addr, _ netip.AddrPort) (bool, error) {
			return dev == m.cfg.Single, nil
		}
		primary := func(context.Context, Config) error { return errors.New("primary not associated") }
		standby := func(context.Context, Config) error {
			if !ready {
				return errors.New("standby identity changed")
			}
			return nil
		}
		var out bytes.Buffer
		err := m.runService(ctx, p, &out, check, primary, standby, "switched", time.Millisecond, time.Millisecond, time.Millisecond)
		cancel()
		want := m.cfg.MLO
		if ready {
			want = m.cfg.Single
		}
		if !errors.Is(err, context.DeadlineExceeded) || m.owned(want) != nil || strings.Contains(out.String(), "switched") != ready {
			t.Fatalf("standby ready=%v expected %s: err=%v log=%s", ready, want, err, out.String())
		}
	}
}
