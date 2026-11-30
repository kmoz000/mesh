package uplink

import (
	"errors"
	"reflect"
	"testing"
)

type fakeOps struct {
	carrier      bool
	master       map[string]string
	log          []string
	failAdd      string
	noopDel      string
	noopAdd      string
	failAfterAdd string
}

type dropDuringProbeOps struct{ *fakeOps }

func (o dropDuringProbeOps) WiredReachable(_, _, _ string) (bool, error) {
	o.carrier = false
	return false, errors.New("network is down")
}

func TestCarrierLossDuringProbeSwitchesInSameTick(t *testing.T) {
	ports := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}}
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "sta0", WiredHealthTarget: "auto"}, dropDuringProbeOps{ports})
	if err != nil {
		t.Fatal(err)
	}
	selected, changed, err := m.Reconcile(true)
	if err != nil || !changed || selected != "sta0" || ports.master["eth1"] != "" || ports.master["sta0"] != "br-lan" {
		t.Fatalf("selected=%q changed=%v ports=%v err=%v", selected, changed, ports.master, err)
	}
}

type addressProbeOps struct {
	*fakeOps
	conflict bool
	err      error
	checks   int
}

type healthOps struct {
	*fakeOps
	healthy bool
	err     error
	checks  int
	target  string
}

func (h *healthOps) WiredReachable(bridge, wired, target string) (bool, error) {
	h.checks++
	h.target = target
	return h.healthy, h.err
}

func (p *addressProbeOps) OwnAddressConflict(_, _ string) (bool, error) {
	p.checks++
	return p.conflict, p.err
}

func (f *fakeOps) Carrier(string) (bool, error)                 { return f.carrier, nil }
func (f *fakeOps) Master(name string) (string, error)           { return f.master[name], nil }
func (f *fakeOps) OwnAddressConflict(_, _ string) (bool, error) { return false, nil }
func (f *fakeOps) Add(bridge, name string) error {
	f.log = append(f.log, "add "+name)
	if name == f.failAdd {
		return errors.New("injected add failure")
	}
	if name != f.noopAdd {
		f.master[name] = bridge
	}
	if name == f.failAfterAdd {
		return errors.New("injected post-add failure")
	}
	return nil
}
func (f *fakeOps) Del(_, name string) error {
	f.log = append(f.log, "del "+name)
	if name != f.noopDel {
		f.master[name] = ""
	}
	return nil
}

func newTestManager(t *testing.T, f *fakeOps) *Manager {
	t.Helper()
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "wmbhsta0"}, f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestWiredMeshFailoverNeverBridgesBoth(t *testing.T) {
	f := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}}
	m := newTestManager(t, f)
	if selected, changed, err := m.Reconcile(false); err != nil || changed || selected != "eth1" {
		t.Fatalf("initial wired: %q %v %v", selected, changed, err)
	}
	f.carrier = false
	if selected, changed, err := m.Reconcile(true); err != nil || !changed || selected != "wmbhsta0" {
		t.Fatalf("failover: %q %v %v", selected, changed, err)
	}
	if !reflect.DeepEqual(f.log, []string{"del eth1", "add wmbhsta0"}) {
		t.Fatalf("failover order: %v", f.log)
	}
	if f.master["eth1"] == "br-lan" && f.master["wmbhsta0"] == "br-lan" {
		t.Fatal("both uplinks forward in the same bridge")
	}
	f.carrier = true
	for i := 0; i < restoreSamples-1; i++ {
		if selected, changed, err := m.Reconcile(true); err != nil || changed || selected != "wmbhsta0" {
			t.Fatalf("premature wired restore %d: %q %v %v", i, selected, changed, err)
		}
	}
	if selected, changed, err := m.Reconcile(true); err != nil || !changed || selected != "eth1" {
		t.Fatalf("wired restore: %q %v %v", selected, changed, err)
	}
	if !reflect.DeepEqual(f.log, []string{"del eth1", "add wmbhsta0", "del wmbhsta0", "add eth1"}) {
		t.Fatalf("restore order: %v", f.log)
	}
}

func TestCarrierUpDegradedWiredFailsOverAndRecovers(t *testing.T) {
	f := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}}
	h := &healthOps{fakeOps: f, healthy: true}
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "wmbhsta0", WiredHealthTarget: "auto"}, h)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Reconcile(true); err != nil {
		t.Fatal(err)
	}
	h.healthy = false
	if selected, changed, err := m.Reconcile(true); err != nil || changed || selected != "eth1" {
		t.Fatalf("one failed wired probe must not switch: %s %t %v", selected, changed, err)
	}
	if selected, changed, err := m.Reconcile(true); err != nil || !changed || selected != "wmbhsta0" {
		t.Fatalf("carrier-up degraded wired did not fail over: %s %t %v", selected, changed, err)
	}
	if f.master["eth1"] != "" || f.master["wmbhsta0"] != "br-lan" || h.target != "auto" {
		t.Fatalf("unsafe masters or target: %+v %s", f.master, h.target)
	}
	h.healthy = true
	for i := 0; i < restoreSamples-1; i++ {
		if selected, changed, err := m.Reconcile(false); err != nil || changed || selected != "wmbhsta0" {
			t.Fatalf("premature restore %d: %s %t %v", i, selected, changed, err)
		}
		if err := m.Restore(); err != nil || f.master["wmbhsta0"] != "br-lan" {
			t.Fatalf("stop restored wired before stable health: %v %v", err, f.master)
		}
	}
	if selected, changed, err := m.Reconcile(true); err != nil || !changed || selected != "eth1" {
		t.Fatalf("healthy wired not restored: %s %t %v", selected, changed, err)
	}
	if !reflect.DeepEqual(f.log, []string{"del eth1", "add wmbhsta0", "del wmbhsta0", "add eth1"}) {
		t.Fatalf("bridge change order: %v", f.log)
	}
}

func TestProbeErrorHoldsTopologyAndStopPreservesMesh(t *testing.T) {
	f := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}}
	h := &healthOps{fakeOps: f, healthy: true}
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "wmbhsta0", WiredHealthTarget: "192.0.2.1"}, h)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Reconcile(true); err != nil {
		t.Fatal(err)
	}
	h.err = errors.New("probe unavailable")
	if _, changed, err := m.Reconcile(true); err == nil || changed || len(f.log) != 0 {
		t.Fatalf("probe error changed management bridge: %t %v %v", changed, err, f.log)
	}
	h.err = nil
	h.healthy = false
	for i := 0; i < failSamples; i++ {
		if _, _, err := m.Reconcile(true); err != nil {
			t.Fatal(err)
		}
	}
	if f.master["wmbhsta0"] != "br-lan" {
		t.Fatal("mesh not active")
	}
	before := len(f.log)
	if err := m.Restore(); err != nil || len(f.log) != before || f.master["wmbhsta0"] != "br-lan" {
		t.Fatalf("stop cut only healthy path: %v %v", err, f.log)
	}
	h.err = errors.New("probe unavailable")
	if err := m.Restore(); err != nil || len(f.log) != before {
		t.Fatalf("probe error cut mesh on stop: %v %v", err, f.log)
	}
}

func TestHealthProbeRequiredWhenConfigured(t *testing.T) {
	f := &fakeOps{master: map[string]string{}}
	if _, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "mesh0", WiredHealthTarget: "auto"}, f); err == nil {
		t.Fatal("accepted health config without a port-pinned health probe")
	}
}

func TestMeshHandoffRefusesDuplicateAddressOrFailedPreflight(t *testing.T) {
	for _, tc := range []struct {
		name     string
		conflict bool
		err      error
	}{
		{name: "duplicate root LAN address", conflict: true},
		{name: "probe unavailable", err: errors.New("injected raw socket failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeOps{carrier: false, master: map[string]string{"eth1": "br-lan"}}
			p := &addressProbeOps{fakeOps: f, conflict: tc.conflict, err: tc.err}
			m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "wmbhsta0"}, p)
			if err != nil {
				t.Fatal(err)
			}
			if _, changed, err := m.Reconcile(true); err == nil || changed {
				t.Fatalf("unsafe handoff accepted: changed=%v err=%v", changed, err)
			}
			if p.checks != 1 || len(f.log) != 0 || f.master["eth1"] != "br-lan" || f.master["wmbhsta0"] != "" {
				t.Fatalf("preflight changed bridge: checks=%d log=%v masters=%v", p.checks, f.log, f.master)
			}
		})
	}
	f := &fakeOps{carrier: false, master: map[string]string{"eth1": "br-lan"}}
	p := &addressProbeOps{fakeOps: f}
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "wmbhsta0"}, p)
	if err != nil {
		t.Fatal(err)
	}
	if selected, changed, err := m.Reconcile(true); err != nil || !changed || selected != "wmbhsta0" {
		t.Fatalf("verified handoff failed: selected=%q changed=%v err=%v", selected, changed, err)
	}
	if p.checks != 1 {
		t.Fatalf("preflight checks=%d", p.checks)
	}
	if _, _, err := m.Reconcile(true); err != nil || p.checks != 1 {
		t.Fatalf("re-probed an already attached mesh: checks=%d err=%v", p.checks, err)
	}
}

func TestFailedMeshAttachRollsBackWired(t *testing.T) {
	f := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}, failAdd: "wmbhsta0"}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(false)
	f.carrier = false
	_, _, err := m.Reconcile(true)
	if err == nil {
		t.Fatal("failed mesh attach was accepted")
	}
	if f.master["eth1"] != "br-lan" || f.master["wmbhsta0"] == "br-lan" {
		t.Fatalf("rollback left unsafe masters: %v", f.master)
	}
	if !reflect.DeepEqual(f.log, []string{"del eth1", "add wmbhsta0", "add eth1"}) {
		t.Fatalf("rollback order: %v", f.log)
	}
}

func TestDetachMustRemoveOldPortBeforeAttachingNew(t *testing.T) {
	f := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}, noopDel: "eth1"}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(false)
	f.carrier = false
	if _, _, err := m.Reconcile(true); err == nil {
		t.Fatal("accepted a no-op wired detach")
	}
	if !reflect.DeepEqual(f.log, []string{"del eth1"}) || f.master["wmbhsta0"] != "" {
		t.Fatalf("attached mesh while wired still bridged: log=%v masters=%v", f.log, f.master)
	}

	f.noopDel = "wmbhsta0"
	f.master["eth1"] = ""
	f.master["wmbhsta0"] = "br-lan"
	f.carrier = true
	if _, _, err := m.Reconcile(true); err != nil { // first stable sample keeps mesh
		t.Fatal(err)
	}
	for i := 1; i < restoreSamples; i++ {
		_, _, err := m.Reconcile(true)
		if i == restoreSamples-1 && err == nil {
			t.Fatal("accepted a no-op mesh detach during wired restore")
		}
	}
	if f.master["eth1"] != "" {
		t.Fatalf("attached wired while mesh still bridged: %v", f.master)
	}
}

func TestNoopAttachRollsBackAndPostAddErrorDoesNotLoop(t *testing.T) {
	f := &fakeOps{carrier: true, master: map[string]string{"eth1": "br-lan"}, noopAdd: "wmbhsta0"}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(false)
	f.carrier = false
	if _, _, err := m.Reconcile(true); err == nil {
		t.Fatal("accepted an attach that did not change bridge membership")
	}
	if f.master["eth1"] != "br-lan" || f.master["wmbhsta0"] != "" {
		t.Fatalf("no-op attach did not restore old port: %v", f.master)
	}

	f.noopAdd = ""
	f.failAfterAdd = "wmbhsta0"
	if _, _, err := m.Reconcile(true); err == nil {
		t.Fatal("post-add error was not reported")
	}
	if f.master["eth1"] != "" || f.master["wmbhsta0"] != "br-lan" {
		t.Fatalf("rollback created a forwarding loop after post-add error: %v", f.master)
	}
}

func TestStopRestoresWiredAndRejectsForeignBridge(t *testing.T) {
	f := &fakeOps{carrier: false, master: map[string]string{"eth1": "br-lan"}}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(true)
	f.carrier = true
	if err := m.Restore(); err != nil {
		t.Fatal(err)
	}
	if f.master["eth1"] != "br-lan" || f.master["wmbhsta0"] != "" {
		t.Fatalf("stop did not restore wired: %v", f.master)
	}
	f.master["wmbhsta0"] = "br-other"
	before := len(f.log)
	if _, _, err := m.Reconcile(true); err == nil || len(f.log) != before {
		t.Fatalf("foreign bridge was modified: err=%v log=%v", err, f.log)
	}
}

func TestAdoptsExistingMeshWhileBackhaulRejoins(t *testing.T) {
	f := &fakeOps{carrier: false, master: map[string]string{"wmbhsta0": "br-lan"}}
	m := newTestManager(t, f)
	if selected, changed, err := m.Reconcile(false); err != nil || changed || selected != "wmbhsta0" {
		t.Fatalf("restart adoption: %q %v %v", selected, changed, err)
	}
	if len(f.log) != 0 {
		t.Fatalf("restart disrupted existing path: %v", f.log)
	}
}

func TestRestoreFailureKeepsMeshForwarding(t *testing.T) {
	f := &fakeOps{carrier: false, master: map[string]string{"wmbhsta0": "br-lan"}, failAdd: "eth1"}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(false)
	f.carrier = true
	if err := m.Restore(); err == nil {
		t.Fatal("restore should report wired attach failure")
	}
	if f.master["wmbhsta0"] != "br-lan" || f.master["eth1"] == "br-lan" {
		t.Fatalf("restore failure lost the working path: %v", f.master)
	}
}

func TestRestoreNoopAttachKeepsMeshForwarding(t *testing.T) {
	f := &fakeOps{carrier: false, master: map[string]string{"wmbhsta0": "br-lan"}, noopAdd: "eth1"}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(false)
	f.carrier = true
	if err := m.Restore(); err == nil {
		t.Fatal("restore accepted a no-op wired attach")
	}
	if f.master["wmbhsta0"] != "br-lan" || f.master["eth1"] != "" {
		t.Fatalf("restore no-op cut the working path: %v", f.master)
	}
}

func TestStopDuringWiredOutageKeepsMeshForwarding(t *testing.T) {
	f := &fakeOps{carrier: false, master: map[string]string{"wmbhsta0": "br-lan"}}
	m := newTestManager(t, f)
	_, _, _ = m.Reconcile(false)
	if err := m.Restore(); err != nil {
		t.Fatal(err)
	}
	if f.master["wmbhsta0"] != "br-lan" || len(f.log) != 0 {
		t.Fatalf("stop cut the only forwarding path: master=%v log=%v", f.master, f.log)
	}
}

func TestRejectsUnsafeNames(t *testing.T) {
	f := &fakeOps{master: map[string]string{}}
	for _, cfg := range []Config{
		{Bridge: "br-lan", Wired: "eth1", Mesh: "eth1"},
		{Bridge: "br-lan", Wired: "../eth1", Mesh: "mesh0"},
		{Bridge: "br-lan", Wired: "eth1", Mesh: ""},
	} {
		if _, err := New(cfg, f); err == nil {
			t.Fatalf("accepted unsafe config %+v", cfg)
		}
	}
}

func TestCarrierEventNoiseCannotAdvanceHealthyDebounce(t *testing.T) {
	o := &healthOps{fakeOps: &fakeOps{carrier: true, master: map[string]string{"sta0": "br-lan"}}, healthy: true}
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "sta0", WiredHealthTarget: "auto"}, o)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < restoreSamples-1; i++ {
		for j := 0; j < 20; j++ {
			if _, changed, err := m.CarrierLoss(true); changed || err != nil {
				t.Fatalf("event %d changed=%v err=%v", j, changed, err)
			}
		}
		if selected, changed, err := m.Reconcile(true); selected != "sta0" || changed || err != nil {
			t.Fatalf("early restoration: %q %v %v", selected, changed, err)
		}
	}
	if o.checks != restoreSamples-1 {
		t.Fatalf("event triggered %d unexpected health probes", o.checks-(restoreSamples-1))
	}
	if selected, changed, err := m.Reconcile(true); selected != "eth1" || !changed || err != nil {
		t.Fatalf("missing restoration: %q %v %v", selected, changed, err)
	}
	o.master["eth1"] = "foreign"
	o.carrier = false
	if _, changed, err := m.CarrierLoss(true); changed || err == nil || o.master["eth1"] != "foreign" {
		t.Fatalf("touched foreign port: changed=%v err=%v", changed, err)
	}
}
