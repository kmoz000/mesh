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

func TestHighRatePeersUseComparableCapacityOnEachInterface(t *testing.T) {
	before := []Sample{sample(1), sample(2)}
	after := append([]Sample(nil), before...)
	for i := range after {
		after[i].TXBytes = 8_000_000
		after[i].TXPackets = 6000
	}
	after[0].RXRate100Kbps, after[0].TXRate100Kbps = 24020, 24020
	after[1].RXRate100Kbps, after[1].TXRate100Kbps = 6005, 6005
	check := func(fast, slow int, source string) {
		t.Helper()
		plan := Plan(before, after, Config{})
		if plan[fast].Weight <= plan[slow].Weight || plan[fast].Efficiency <= plan[slow].Efficiency ||
			plan[fast].EfficiencySource != source || plan[slow].EfficiencySource != source {
			t.Fatalf("capacity ranking (%s): %+v", source, plan)
		}
	}
	check(0, 1, "phy")
	// Same delivered bytes, but the radio advertising the faster PHY now
	// takes four times as much airtime. A measured ranking should reverse.
	after[0].TXDurationUS, after[1].TXDurationUS = 320000, 80000
	check(1, 0, "bytes_per_airtime")
	after[1].HaveDuration = false
	check(0, 1, "phy")
	after[1].HaveDuration = true
	after[1].AssocBootNS = 100
	check(0, 1, "phy")
	after[1].AssocBootNS = 0
	after[1].IfIndex++
	check(0, 1, "phy")
}

func TestEpochTrafficWrapResetAndExtremeRates(t *testing.T) {
	before, after := sample(1), sample(1)
	before.TXBytesBits, after.TXBytesBits = 32, 32
	before.TXBytes, after.TXBytes = (1<<32)-1000, 1000
	after.TXDurationUS = 1000
	if e := epochTraffic(before, after); e.txBytes != 2000 || e.airRate != 160 {
		t.Fatalf("32-bit rollover: %+v", e)
	}
	before.TXBytes = 1100
	if e := epochTraffic(before, after); e.txBytes != 0 || e.airRate != 0 {
		t.Fatal("small reset accepted")
	}
	before.TXBytesBits = 64
	if e := epochTraffic(before, after); e.txBytes != 0 || e.airRate != 0 {
		t.Fatal("counter-width change accepted")
	}
	before.TXBytes, after.TXBytesBits, after.TXBytes = 0, 64, ^uint64(0)
	if e := epochTraffic(before, after); e.airRate != ^uint32(0) {
		t.Fatalf("overflow produced rate %d", e.airRate)
	}
	after.RXRate100Kbps, after.TXRate100Kbps = ^uint32(0), ^uint32(0)-2
	if got := phyRate(after); got != ^uint32(0)-1 {
		t.Fatalf("averaging overflow: %d", got)
	}
}

func TestPHYSchedulerUsesTrafficDirection(t *testing.T) {
	before := []Sample{sample(1), sample(2)}
	after := append([]Sample(nil), before...)
	after[0].TXRate100Kbps, after[0].RXRate100Kbps = 1000, 9000
	after[1].TXRate100Kbps, after[1].RXRate100Kbps = 3000, 3000
	for _, tc := range []struct {
		tx, rx uint64
		want   uint32
	}{
		{8_000_000, 0, 1000}, {0, 8_000_000, 9000}, {4_000_000, 4_000_000, 1800},
		{1_000_000, 7_000_000, 4500}, {1 << 60, 1 << 60, 1800},
	} {
		for i := range after {
			after[i].TXBytes, after[i].RXBytes = tc.tx, tc.rx
		}
		plan := Plan(before, after, Config{HysteresisPct: 1})
		if plan[0].TXBytes != tc.tx || plan[0].RXBytes != tc.rx || plan[0].EfficiencyRate100Kbps != tc.want || (plan[0].Weight > plan[1].Weight) != (tc.want > 3000) {
			t.Fatalf("tx=%d rx=%d expected PHY %d: %+v", tc.tx, tc.rx, tc.want, plan)
		}
	}
	after[0].TXRate100Kbps = 0
	if plan := Plan(before, after, Config{}); plan[0].EfficiencySource != "unavailable" {
		t.Fatalf("missing active TX rate: %+v", plan)
	}
}
