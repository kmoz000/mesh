package routefailover

import (
	"errors"
	"reflect"
	"testing"
)

type fakeOps struct {
	addr               map[string]bool
	ownersErr          error
	ownersOverride     []string
	ownersByHost       map[string][]string
	routes             []Route
	hostRoutes         []Route
	unsafeMove         bool
	failHost           bool
	postHostFail       bool
	dropHostOnDel      bool
	log                []string
	noopDel            string
	noopAdd            string
	failAdd            string
	postDelFail        string
	failRoute          bool
	postRouteFail      bool
	postRouteAmbiguous bool
}

func (f *fakeOps) HasAddress(name, _ string) (bool, error) { return f.addr[name], nil }
func (f *fakeOps) AddressOwners(host string) ([]string, error) {
	if f.ownersErr != nil {
		return nil, f.ownersErr
	}
	if owners, ok := f.ownersByHost[host]; ok {
		return append([]string(nil), owners...), nil
	}
	if f.ownersOverride != nil {
		return append([]string(nil), f.ownersOverride...), nil
	}
	var owners []string
	for name, has := range f.addr {
		if has {
			owners = append(owners, name)
		}
	}
	return owners, nil
}
func (f *fakeOps) AddAddress(name, _ string) error {
	f.log = append(f.log, "add "+name)
	if name == f.failAdd {
		return errors.New("injected add failure")
	}
	if name != f.noopAdd {
		f.addr[name] = true
	}
	return nil
}
func (f *fakeOps) DelAddress(name, _ string) error {
	f.log = append(f.log, "del "+name)
	if name != f.noopDel {
		f.addr[name] = false
		if f.dropHostOnDel {
			f.hostRoutes = nil
		}
	}
	if name == f.postDelFail {
		return errors.New("injected error after address removal")
	}
	return nil
}
func (f *fakeOps) DefaultRoutes() ([]Route, error) { return append([]Route(nil), f.routes...), nil }
func (f *fakeOps) ReplaceDefault(r Route) error {
	f.log = append(f.log, "route "+r.Device)
	if f.failRoute {
		return errors.New("injected route failure")
	}
	replaced := false
	for i := range f.routes {
		if f.routes[i].Metric == r.Metric {
			f.routes[i] = r
			replaced = true
			break
		}
	}
	if !replaced {
		f.routes = append(f.routes, r)
	}
	if f.postRouteAmbiguous {
		f.routes = append(f.routes, Route{Gateway: "192.0.2.1", Device: "eth0", Metric: r.Metric})
		return errors.New("injected error with ambiguous route state")
	}
	if f.postRouteFail {
		return errors.New("injected error after route replace")
	}
	return nil
}

func (f *fakeOps) HostRoutes(string) ([]Route, error) {
	return append([]Route(nil), f.hostRoutes...), nil
}
func (f *fakeOps) ReplaceHost(_ string, r Route) error {
	f.log = append(f.log, "host "+r.Device)
	if f.failHost {
		return errors.New("injected host route failure")
	}
	f.hostRoutes = []Route{r}
	if f.postHostFail {
		return errors.New("injected error after host route replace")
	}
	return nil
}
func (f *fakeOps) PreMoveSafe(_, _, _, _ string, _ int) error {
	if f.unsafeMove {
		return errors.New("foreign dependent route")
	}
	return nil
}

func hostManager(t *testing.T, f *fakeOps) *Manager {
	t.Helper()
	m, err := New(Config{MLO: "wmbhmld0", Single: "wmbhsta0", Address: "10.98.98.2/30", Gateway: "10.98.98.1", Metric: 100, ServiceHost: "198.18.20.1"}, f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func hostInitialOps() *fakeOps {
	return &fakeOps{addr: map[string]bool{"wmbhmld0": true},
		routes:     []Route{{Gateway: "192.0.2.1", Device: "eth0", Metric: 1}},
		hostRoutes: []Route{{Gateway: "10.98.98.1", Device: "wmbhmld0", Metric: 100}}}
}

func TestServiceHostMovesWithoutTouchingExternalDefault(t *testing.T) {
	f := hostInitialOps()
	m := hostManager(t, f)
	if owner, err := m.InspectOwner(); err != nil || owner != "wmbhmld0" {
		t.Fatalf("initial owner=%q err=%v", owner, err)
	}
	changed, err := m.Reconcile("wmbhsta0")
	if err != nil || !changed || m.Selected() != "wmbhsta0" ||
		!reflect.DeepEqual(f.log, []string{"del wmbhmld0", "add wmbhsta0", "host wmbhsta0"}) ||
		f.routes[0].Device != "eth0" || f.hostRoutes[0].Device != "wmbhsta0" {
		t.Fatalf("host move: changed=%v err=%v log=%v default=%v host=%v", changed, err, f.log, f.routes, f.hostRoutes)
	}
	if changed, err := m.Reconcile("wmbhmld0"); err != nil || !changed ||
		f.hostRoutes[0].Device != "wmbhmld0" || f.routes[0].Device != "eth0" {
		t.Fatalf("host return: changed=%v err=%v default=%v host=%v", changed, err, f.routes, f.hostRoutes)
	}
}

func TestServiceHostConfigurationRequiresPlainIPv4AndHostOps(t *testing.T) {
	base := Config{MLO: "wmbhmld0", Single: "wmbhsta0", Address: "10.98.98.2/30", Gateway: "10.98.98.1"}
	for _, invalid := range []string{"10.98.98.2", "198.18.20.1/32", "::1", "0.0.0.0", "224.0.0.1"} {
		cfg := base
		cfg.ServiceHost = invalid
		if _, err := New(cfg, hostInitialOps()); err == nil {
			t.Fatalf("invalid host accepted: %q", invalid)
		}
	}
	base.ServiceHost = "198.18.20.1"
	var legacy Ops = hostInitialOps()
	if _, err := New(base, struct{ Ops }{legacy}); err == nil {
		t.Fatal("host mode accepted operations without host route support")
	}
}

func TestServiceHostRefusesForeignRouteAndManagedDefaultBeforeMutation(t *testing.T) {
	for _, mode := range []string{"foreign", "dependent", "default"} {
		f := hostInitialOps()
		switch mode {
		case "foreign":
			f.hostRoutes[0].Gateway = "192.0.2.254"
		case "dependent":
			f.unsafeMove = true
		case "default":
			f.routes = append(f.routes, Route{Gateway: "10.98.98.1", Device: "wmbhmld0", Metric: 100})
		}
		m := hostManager(t, f)
		changed, err := m.Reconcile("wmbhsta0")
		if err == nil || changed || len(f.log) != 0 || !f.addr["wmbhmld0"] || f.addr["wmbhsta0"] {
			t.Fatalf("%s mutated: changed=%v err=%v log=%v", mode, changed, err, f.log)
		}
	}
}

func TestServiceHostFailedReplaceRestoresAddressAndHost(t *testing.T) {
	f := hostInitialOps()
	f.failHost = true
	m := hostManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("failed host route replace accepted")
	}
	if !f.addr["wmbhmld0"] || f.addr["wmbhsta0"] || f.hostRoutes[0].Device != "wmbhmld0" {
		t.Fatalf("failed replace lost original path: addr=%v host=%v", f.addr, f.hostRoutes)
	}
	f = hostInitialOps()
	f.postHostFail = true
	m = hostManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("post-effect error not reported")
	}
	if f.addr["wmbhmld0"] || !f.addr["wmbhsta0"] || f.hostRoutes[0].Device != "wmbhsta0" {
		t.Fatalf("post-effect error duplicated address: addr=%v host=%v", f.addr, f.hostRoutes)
	}
}

func TestServiceHostRestoresKernelDroppedRouteAfterAddressFailure(t *testing.T) {
	f := hostInitialOps()
	f.dropHostOnDel = true
	f.failAdd = "wmbhsta0"
	m := hostManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("failed address add accepted")
	}
	if !f.addr["wmbhmld0"] || f.addr["wmbhsta0"] || len(f.hostRoutes) != 1 ||
		f.hostRoutes[0].Device != "wmbhmld0" {
		t.Fatalf("kernel-deleted route was not restored: addr=%v host=%v log=%v", f.addr, f.hostRoutes, f.log)
	}
}

func testManager(t *testing.T, f *fakeOps) *Manager {
	t.Helper()
	m, err := New(Config{MLO: "wmbhmld0", Single: "wmbhsta0", Address: "10.98.98.2/30", Gateway: "10.98.98.1", Metric: 100}, f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func initialOps() *fakeOps {
	return &fakeOps{addr: map[string]bool{"wmbhmld0": true},
		routes: []Route{{Gateway: "10.98.98.1", Device: "wmbhmld0", Metric: 100}}}
}

func TestRefusesStaleFallbackAddressOwnerWithoutMutation(t *testing.T) {
	f := &fakeOps{addr: map[string]bool{"wmbhsta0": true},
		routes: []Route{{Gateway: "10.98.98.1", Device: "wmbhsta0", Metric: 100}}}
	m, err := New(Config{MLO: "wmbhmld0", Single: "wmbhsta1", Address: "10.98.98.2/30", Gateway: "10.98.98.1"}, f)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := m.Reconcile("wmbhsta1")
	if err == nil || changed || len(f.log) != 0 || !f.addr["wmbhsta0"] || f.addr["wmbhsta1"] || f.routes[0].Device != "wmbhsta0" {
		t.Fatalf("stale fallback was disturbed or duplicate created: changed=%v err=%v log=%v addr=%v routes=%v", changed, err, f.log, f.addr, f.routes)
	}
}

func TestRefusesAddressOwnerInspectionFailureWithoutMutation(t *testing.T) {
	f := initialOps()
	f.ownersErr = errors.New("injected address enumeration failure")
	m := testManager(t, f)
	changed, err := m.Reconcile("wmbhsta0")
	if err == nil || changed || len(f.log) != 0 || !f.addr["wmbhmld0"] || f.routes[0].Device != "wmbhmld0" {
		t.Fatalf("address ownership inspection failure disturbed fallback: changed=%v err=%v log=%v addr=%v routes=%v", changed, err, f.log, f.addr, f.routes)
	}
}

func TestRefusesSameHostWithDifferentPrefixWithoutMutation(t *testing.T) {
	f := &fakeOps{addr: map[string]bool{}, ownersOverride: []string{"wmbhsta0"}}
	m := testManager(t, f)
	changed, err := m.Reconcile("wmbhsta0")
	if err == nil || changed || len(f.log) != 0 || f.addr["wmbhsta0"] {
		t.Fatalf("unexpected prefix was overwritten: changed=%v err=%v log=%v addr=%v", changed, err, f.log, f.addr)
	}
}

func TestMovesAddressAndRouteInOrder(t *testing.T) {
	f := initialOps()
	m := testManager(t, f)
	if changed, err := m.Reconcile("wmbhmld0"); err != nil || changed {
		t.Fatalf("adopt current MLO: changed=%v err=%v", changed, err)
	}
	if changed, err := m.Reconcile("wmbhsta0"); err != nil || !changed {
		t.Fatalf("fallback: changed=%v err=%v", changed, err)
	}
	if !reflect.DeepEqual(f.log, []string{"del wmbhmld0", "add wmbhsta0", "route wmbhsta0"}) ||
		f.addr["wmbhmld0"] || !f.addr["wmbhsta0"] || f.routes[0].Device != "wmbhsta0" {
		t.Fatalf("bad fallback state: log=%v addr=%v route=%v", f.log, f.addr, f.routes)
	}
	if changed, err := m.Reconcile("wmbhmld0"); err != nil || !changed || m.Selected() != "wmbhmld0" {
		t.Fatalf("return to MLO: changed=%v err=%v selected=%s", changed, err, m.Selected())
	}
	if f.addr["wmbhsta0"] || !f.addr["wmbhmld0"] || f.routes[0].Device != "wmbhmld0" {
		t.Fatalf("bad MLO restoration: addr=%v route=%v", f.addr, f.routes)
	}
}

func TestRefusesNoopRemovalBeforeDuplicateAddress(t *testing.T) {
	f := initialOps()
	f.noopDel = "wmbhmld0"
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("accepted no-op address removal")
	}
	if f.addr["wmbhsta0"] || !reflect.DeepEqual(f.log, []string{"del wmbhmld0"}) {
		t.Fatalf("created duplicate address: log=%v addr=%v", f.log, f.addr)
	}
}

func TestRemovalErrorAfterEffectRestoresOldAddress(t *testing.T) {
	f := initialOps()
	f.postDelFail = "wmbhmld0"
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("accepted removal error")
	}
	if !f.addr["wmbhmld0"] || f.addr["wmbhsta0"] || f.routes[0].Device != "wmbhmld0" {
		t.Fatalf("removal error lost original path: addr=%v route=%v", f.addr, f.routes)
	}
}

func TestNoopAndFailedAddRestoreOldAddress(t *testing.T) {
	for _, mode := range []string{"noop", "fail"} {
		f := initialOps()
		if mode == "noop" {
			f.noopAdd = "wmbhsta0"
		} else {
			f.failAdd = "wmbhsta0"
		}
		m := testManager(t, f)
		if _, err := m.Reconcile("wmbhsta0"); err == nil {
			t.Fatalf("%s add was accepted", mode)
		}
		if !f.addr["wmbhmld0"] || f.addr["wmbhsta0"] || f.routes[0].Device != "wmbhmld0" {
			t.Fatalf("%s add lost old path: addr=%v route=%v", mode, f.addr, f.routes)
		}
	}
}

func TestRouteErrorAfterEffectDoesNotDuplicateAddress(t *testing.T) {
	f := initialOps()
	f.postRouteFail = true
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("post-route error not reported")
	}
	if f.addr["wmbhmld0"] || !f.addr["wmbhsta0"] || f.routes[0].Device != "wmbhsta0" || m.Selected() != "wmbhsta0" {
		t.Fatalf("unsafe rollback after route changed: addr=%v route=%v selected=%s", f.addr, f.routes, m.Selected())
	}
}

func TestAmbiguousPostRouteStateDoesNotRemoveTargetAddress(t *testing.T) {
	f := initialOps()
	f.postRouteAmbiguous = true
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("ambiguous route state was accepted")
	}
	if f.addr["wmbhmld0"] || !f.addr["wmbhsta0"] || m.Selected() != "" {
		t.Fatalf("ambiguous route rollback lost target or advertised a selection: addr=%v selected=%q", f.addr, m.Selected())
	}
}

func TestRouteFailureRollsAddressBackOnlyAfterVerifiedRemoval(t *testing.T) {
	f := initialOps()
	f.failRoute = true
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("route failure not reported")
	}
	if !f.addr["wmbhmld0"] || f.addr["wmbhsta0"] || f.routes[0].Device != "wmbhmld0" {
		t.Fatalf("route failure lost original path: addr=%v route=%v", f.addr, f.routes)
	}

	f = initialOps()
	f.failRoute = true
	f.noopDel = "wmbhsta0"
	m = testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("rollback no-op was accepted")
	}
	if f.addr["wmbhmld0"] || !f.addr["wmbhsta0"] {
		t.Fatalf("rollback created duplicate address: %v", f.addr)
	}
}

func TestRouteFailurePreservesAddressAlreadyOnTarget(t *testing.T) {
	f := &fakeOps{addr: map[string]bool{"wmbhsta0": true}, failRoute: true}
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil {
		t.Fatal("accepted route failure")
	}
	if !f.addr["wmbhsta0"] || f.addr["wmbhmld0"] || m.Selected() != "" {
		t.Fatalf("removed pre-existing target address or reported an unverified selection: addr=%v log=%v selected=%q", f.addr, f.log, m.Selected())
	}
}

func TestPreferredExternalDefaultKeepsEthernetAndMovesBackhaulAddress(t *testing.T) {
	f := initialOps()
	external := Route{Gateway: "192.168.24.1", Device: "eth0", Metric: 0}
	f.routes = []Route{external}
	m := testManager(t, f)
	if changed, err := m.Reconcile("wmbhsta0"); err != nil || !changed {
		t.Fatalf("address-only handoff: changed=%v err=%v", changed, err)
	}
	if !reflect.DeepEqual(f.routes, []Route{external}) || f.addr["wmbhmld0"] || !f.addr["wmbhsta0"] {
		t.Fatalf("ethernet route or address changed incorrectly: routes=%v addr=%v", f.routes, f.addr)
	}
	// If the independent Ethernet default disappears, install the managed
	// route on the already selected backhaul without moving its address again.
	f.routes = nil
	if changed, err := m.Reconcile("wmbhsta0"); err != nil || !changed || len(f.routes) != 1 || f.routes[0].Device != "wmbhsta0" {
		t.Fatalf("backhaul default after Ethernet loss: changed=%v err=%v routes=%v", changed, err, f.routes)
	}
	// Ethernet can return while the managed route remains. Move only the
	// managed metric, retaining Ethernet as the preferred default.
	f.routes = append(f.routes, external)
	if changed, err := m.Reconcile("wmbhmld0"); err != nil || !changed {
		t.Fatalf("MLO return with Ethernet preferred: changed=%v err=%v", changed, err)
	}
	if len(f.routes) != 2 || f.routes[0].Device != "wmbhmld0" || f.routes[1] != external {
		t.Fatalf("foreign default was overwritten: %v", f.routes)
	}
}

func TestRejectsForeignDefaultRouteAndUnsafeConfig(t *testing.T) {
	f := initialOps()
	f.routes = []Route{{Gateway: "192.0.2.1", Device: "eth0", Metric: 100}}
	m := testManager(t, f)
	if _, err := m.Reconcile("wmbhsta0"); err == nil || len(f.log) != 0 {
		t.Fatalf("foreign route was modified: err=%v log=%v", err, f.log)
	}
	f.routes = []Route{{Gateway: "192.0.2.1", Device: "wmbhmld0", Metric: 0}}
	if _, err := m.Reconcile("wmbhsta0"); err == nil || len(f.log) != 0 {
		t.Fatalf("foreign backhaul route was modified: err=%v log=%v", err, f.log)
	}
	for _, cfg := range []Config{
		{MLO: "mld0", Single: "mld0", Address: "10.98.98.2/30", Gateway: "10.98.98.1"},
		{MLO: "../mld0", Single: "sta0", Address: "10.98.98.2/30", Gateway: "10.98.98.1"},
		{MLO: "mld0", Single: "sta0", Address: "10.98.98.2/30", Gateway: "192.0.2.1"},
	} {
		if _, err := New(cfg, f); err == nil {
			t.Fatalf("accepted unsafe config %+v", cfg)
		}
	}
}
