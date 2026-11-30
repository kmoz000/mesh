//go:build linux

package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/ptmp"
)

func TestTDMARolesUseConfiguredManager(t *testing.T) {
	t.Setenv("WMESH_TDMA_ENABLE", "1")
	t.Setenv("WMESH_TDMA_INTERVAL_MS", "invalid")
	for _, role := range []func([]string) error{runController, runAgent} {
		if err := role(nil); err == nil || !strings.Contains(err.Error(), "WMESH_TDMA_INTERVAL_MS") {
			t.Fatalf("role did not validate scheduler: %v", err)
		}
	}
}

func TestTDMAManagerLiveWeightsAndGate(t *testing.T) {
	t.Setenv("WMESH_TDMA_ENABLE", "1")
	t.Setenv("WMESH_TDMA_APPLY_EXPERIMENTAL", "0")
	m, err := newTDMAManagerFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s := ptmp.Sample{Interface: "ath4", IfIndex: 4, MAC: [6]byte{1}, CurrentWeight: 256, HaveWeight: true, InactiveMs: 6000}
	m.collect = func(string, []string) ([]ptmp.Sample, []ptmp.Interface, error) { return []ptmp.Sample{s}, nil, nil }
	m.apply = func(plan []ptmp.Allocation) ([]ptmp.Allocation, error) {
		if plan[0].OldWeight != s.CurrentWeight {
			t.Fatalf("used %d; live weight %d", plan[0].OldWeight, s.CurrentWeight)
		}
		s.CurrentWeight = plan[0].Weight
		return plan, nil
	}
	run := func() { m.wg.Add(1); m.work() }
	run()
	if m.applyEnabled || s.CurrentWeight != 256 || len(m.owned) != 0 {
		t.Fatal("read-only gate allowed a weight change")
	}
	m.applyEnabled = true
	m.planCfg.HysteresisPct = 1 // permit the final 240 -> 256 step
	run()
	if s.CurrentWeight != 192 || len(m.owned) != 1 {
		t.Fatalf("first write=%d leases=%v", s.CurrentWeight, m.owned)
	}
	s.InactiveMs = 0
	run()
	run()
	if s.CurrentWeight != 256 || len(m.owned) != 0 {
		t.Fatalf("return to original weight=%d leases=%v", s.CurrentWeight, m.owned)
	}
}

func TestTDMACloseWaitsForOwnedWrites(t *testing.T) {
	t.Setenv("WMESH_TDMA_ENABLE", "1")
	t.Setenv("WMESH_TDMA_APPLY_EXPERIMENTAL", "1")
	m, err := newTDMAManagerFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s := ptmp.Sample{Interface: "ath4", IfIndex: 4, MAC: [6]byte{1}, CurrentWeight: 256, HaveWeight: true, InactiveMs: 6000}
	m.collect = func(string, []string) ([]ptmp.Sample, []ptmp.Interface, error) { return []ptmp.Sample{s}, nil, nil }
	started, release := make(chan struct{}), make(chan struct{})
	m.apply = func(a []ptmp.Allocation) ([]ptmp.Allocation, error) { close(started); <-release; return a, nil }
	var restored []ptmp.Allocation
	m.restore = func(a []ptmp.Allocation) error { restored = a; return nil }
	m.reconcile(time.Now())
	<-started
	done := make(chan struct{})
	go func() { m.close(); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		stopped := m.stopped
		m.mu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("close did not start")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not drain")
	}
	if len(restored) != 1 || restored[0].OldWeight != 256 || restored[0].Weight != 192 {
		t.Fatalf("owned restore: %+v", restored)
	}
}

func TestTDMAPendingRollbackKeepsPriorOwnedWeight(t *testing.T) {
	t.Setenv("WMESH_TDMA_ENABLE", "1")
	t.Setenv("WMESH_TDMA_APPLY_EXPERIMENTAL", "1")
	m, err := newTDMAManagerFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s := ptmp.Sample{Interface: "ath4", IfIndex: 4, MAC: [6]byte{1}, CurrentWeight: 256, HaveWeight: true, InactiveMs: 6000}
	m.collect = func(string, []string) ([]ptmp.Sample, []ptmp.Interface, error) { return []ptmp.Sample{s}, nil, nil }
	m.apply = func(plan []ptmp.Allocation) ([]ptmp.Allocation, error) {
		s.CurrentWeight = plan[0].Weight
		return plan, nil
	}
	run := func() { m.wg.Add(1); m.work() }
	run()
	// The setter and rollback both lost readback. Its candidate is 144 and
	// its predecessor is 192. Both are attributable to our own writes.
	m.apply = func(plan []ptmp.Allocation) ([]ptmp.Allocation, error) {
		return plan, errors.New("readback unavailable")
	}
	run()
	if len(m.owned) != 2 {
		t.Fatalf("pending guarded choices: %+v", m.owned)
	}
	for _, a := range m.owned {
		if a.OldWeight != 256 {
			t.Fatalf("original baseline lost: %+v", a)
		}
	}
	// A live external write invalidates both receipts.
	s.CurrentWeight = 290
	m.applyEnabled = false
	run()
	if len(m.owned) != 0 {
		t.Fatalf("external weight still owned: %+v", m.owned)
	}
}
