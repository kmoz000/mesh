package ptmp

import (
	"reflect"
	"testing"
)

func sample(mac byte) Sample {
	return Sample{Interface: "ath0", IfIndex: 7, MAC: [6]byte{2, 0, 0, 0, 0, mac},
		SignalDBm: -60, InactiveMs: 10, RXRate100Kbps: 3000, TXRate100Kbps: 3000,
		HaveBytes: true, HaveTXPackets: true, HaveRetries: true, HaveFailed: true,
		HaveDuration: true, HaveWeight: true, CurrentWeight: 256}
}

func TestPlanRewardsDemandAndEfficiency(t *testing.T) {
	p1, p2 := sample(1), sample(2)
	c1, c2 := p1, p2
	c1.RXBytes, c1.TXBytes, c1.TXPackets = 2_000_000, 2_000_000, 1000
	c1.RXRate100Kbps, c1.TXRate100Kbps = 8000, 8000
	c2.RXBytes, c2.TXBytes, c2.TXPackets = 20_000, 20_000, 20
	c2.RXRate100Kbps, c2.TXRate100Kbps = 500, 500
	plan := Plan([]Sample{p1, p2}, []Sample{c1, c2}, Config{MaxStepPct: 100})
	if len(plan) != 2 || plan[0].Weight <= plan[1].Weight {
		t.Fatalf("unexpected plan: %+v", plan)
	}
}

func TestPlanPenalizesRetriesWithoutStarvation(t *testing.T) {
	p1, p2 := sample(1), sample(2)
	c1, c2 := p1, p2
	for _, s := range []*Sample{&c1, &c2} {
		s.RXBytes, s.TXBytes, s.TXPackets = 1_000_000, 1_000_000, 1000
	}
	c2.TXRetries, c2.TXFailed = 900, 200
	plan := Plan([]Sample{p1, p2}, []Sample{c1, c2}, Config{MinWeight: 64, MaxStepPct: 100})
	if plan[1].Weight >= plan[0].Weight || plan[1].Weight < 64 {
		t.Fatalf("retry plan: %+v", plan)
	}
}

func TestPlanIdleFloorAndStepLimit(t *testing.T) {
	p1, p2 := sample(1), sample(2)
	c1, c2 := p1, p2
	c1.RXBytes, c1.TXBytes = 10_000_000, 10_000_000
	c2.InactiveMs = 60_000
	plan := Plan([]Sample{p1, p2}, []Sample{c1, c2}, Config{MinWeight: 64, MaxStepPct: 25})
	if plan[0].Weight > 320 || plan[1].Weight < 192 { // one epoch changes at most 25% from 256
		t.Fatalf("step limiting failed: %+v", plan)
	}
}

func TestPlanDeterministicAndBounded(t *testing.T) {
	p := sample(2)
	c := p
	c.RXBytes = 9_000_000
	a := Plan([]Sample{p}, []Sample{c}, Config{})
	b := Plan([]Sample{p}, []Sample{c}, Config{})
	if !reflect.DeepEqual(a, b) || len(a) != 1 || a[0].Weight < 64 || a[0].Weight > 1024 {
		t.Fatalf("non-deterministic or unbounded: %+v / %+v", a, b)
	}
}

func TestPlanNormalizesEachInterfaceIndependently(t *testing.T) {
	p1, p2 := sample(1), sample(2)
	p2.Interface, p2.IfIndex = "ath1", 8
	c1, c2 := p1, p2
	c1.RXBytes = 10_000_000
	c2.RXBytes = 10_000
	plan := Plan([]Sample{p1, p2}, []Sample{c1, c2}, Config{MaxStepPct: 100})
	if len(plan) != 2 || plan[0].Weight != 256 || plan[1].Weight != 256 {
		t.Fatalf("cross-radio demand distorted local weights: %+v", plan)
	}
}
