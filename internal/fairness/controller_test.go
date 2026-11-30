package fairness

import "testing"

func sample(epoch uint64, up, down, upDemand, downDemand uint64) Observation {
	return Observation{
		Epoch: epoch, PathID: "verified-parent-A", SourceBound: true, Fresh: true,
		Capacity:  [2]uint64{1_400_000_000, 1_400_000_000},
		Demand:    [2]uint64{upDemand, downDemand},
		Goodput:   [2]uint64{up, down},
		BaseRTTUS: [2]uint64{2_000, 2_000},
		RTTUS:     [2]uint64{5_000, 5_000},
	}
}

func TestSustainedContentionThenCapacityDerivedCap(t *testing.T) {
	var c Controller
	for i := uint64(1); i <= 2; i++ {
		if a := c.Step(sample(i, 1_300_000_000, 200_000_000, 2_000_000_000, 2_000_000_000)); a.LimitBps != 0 {
			t.Fatalf("early action: %+v", a)
		}
	}
	a := c.Step(sample(3, 1_300_000_000, 200_000_000, 2_000_000_000, 2_000_000_000))
	if a.Direction != Uplink || a.LimitBps != 975_000_000 || a.Reason != "trial_cap" {
		t.Fatalf("unexpected bounded first step: %+v", a)
	}
	// A different measured capacity pair must produce a different cap; no
	// T2, Wi-Fi generation, band or channel width is encoded in the planner.
	var other Controller
	for i := uint64(1); i <= 3; i++ {
		o := sample(i, 550_000_000, 50_000_000, 800_000_000, 800_000_000)
		o.Capacity = [2]uint64{600_000_000, 600_000_000}
		a = other.Step(o)
	}
	if a.Direction != Uplink || a.LimitBps != 412_500_000 {
		t.Fatalf("static cap or wrong scaling: %+v", a)
	}
}

func TestNoCapForOneWayOrUnprovenCongestion(t *testing.T) {
	for _, mutate := range []func(*Observation){
		func(o *Observation) { o.Demand[1] = 10_000_000 },
		func(o *Observation) { o.RTTUS = o.BaseRTTUS },
		func(o *Observation) { o.Goodput[1] = 1_000_000_000 },
	} {
		var c Controller
		for i := uint64(1); i <= 20; i++ {
			o := sample(i, 1_300_000_000, 200_000_000, 2_000_000_000, 2_000_000_000)
			mutate(&o)
			if a := c.Step(o); a.LimitBps != 0 {
				t.Fatalf("unproven contention applied cap: %+v", a)
			}
		}
	}
}

func TestAlternatingDominanceDoesNotCountAsSustainedPressure(t *testing.T) {
	var c Controller
	for epoch := uint64(1); epoch <= 1000; epoch++ {
		o := sample(epoch, 1_300_000_000, 200_000_000, 2_000_000_000, 2_000_000_000)
		if epoch%2 == 0 {
			o.Goodput[0], o.Goodput[1] = o.Goodput[1], o.Goodput[0]
		}
		if a := c.Step(o); a.LimitBps != 0 {
			t.Fatalf("oscillating demand triggered cap at %d: %+v", epoch, a)
		}
	}
}

func TestCapReleasesWhenDemandIsSatisfied(t *testing.T) {
	var c Controller
	for epoch := uint64(1); epoch <= 3; epoch++ {
		c.Step(sample(epoch, 1_300_000_000, 200_000_000, 2_000_000_000, 2_000_000_000))
	}
	for epoch := uint64(4); epoch <= 5; epoch++ {
		o := sample(epoch, 800_000_000, 650_000_000, 800_000_000, 650_000_000)
		o.RTTUS = [2]uint64{3_000, 3_000}
		c.Step(o)
	}
	if c.limit != 0 {
		t.Fatalf("cap persisted after both demands were met: %d", c.limit)
	}
}

func TestStalePathDriftAndRegressionRelease(t *testing.T) {
	for _, mutate := range []func(*Observation){
		func(o *Observation) { o.Fresh = false },
		func(o *Observation) { o.SourceBound = false },
		func(o *Observation) { o.PathID = "different-parent" },
		func(o *Observation) { o.Goodput = [2]uint64{300_000_000, 200_000_000} },
		func(o *Observation) { o.RTTUS[1] = 7_000 },
		func(o *Observation) { o.LossPPM[1] = 30_000 },
		func(o *Observation) { o.Capacity[0] = 1_000_000_000 },
	} {
		var c Controller
		for i := uint64(1); i <= 3; i++ {
			c.Step(sample(i, 1_300_000_000, 200_000_000, 2_000_000_000, 2_000_000_000))
		}
		o := sample(4, 900_000_000, 600_000_000, 2_000_000_000, 2_000_000_000)
		mutate(&o)
		if a := c.Step(o); a.LimitBps != 0 || a.Direction != NoDirection {
			t.Fatalf("did not release on invalid evidence: %+v", a)
		}
	}
}

func TestAdversarialEpochsNeverEmitUnmeasuredOrUnsupportedCap(t *testing.T) {
	var c Controller
	seed := uint64(0x20261129)
	for epoch := uint64(1); epoch <= 10_000; epoch++ {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		o := sample(epoch, 300_000_000+(seed%1_000_000_000),
			100_000_000+(seed>>17)%1_000_000_000,
			200_000_000+(seed>>9)%2_000_000_000,
			200_000_000+(seed>>27)%2_000_000_000)
		profile := (epoch / 100) % 3
		o.Capacity[0] = 500_000_000 + profile*500_000_000
		o.Capacity[1] = 700_000_000 + profile*300_000_000
		o.Goodput[0] = min(o.Goodput[0], o.Capacity[0])
		o.Goodput[1] = min(o.Goodput[1], o.Capacity[1])
		if epoch%100 < 30 {
			o.Goodput[0], o.Goodput[1] = o.Capacity[0]*9/10, o.Capacity[1]/10
			o.Demand[0], o.Demand[1] = o.Capacity[0]*2, o.Capacity[1]*2
		}
		if epoch%71 == 0 {
			o.Fresh = false
		}
		if epoch%89 == 0 {
			o.PathID = "verified-parent-B"
		}
		a := c.Step(o)
		if a.LimitBps > 0 && (a.Direction == NoDirection || a.LimitBps > o.Capacity[a.Direction] || !o.Fresh || !o.SourceBound) {
			t.Fatalf("unsupported cap at epoch %d: %+v %+v", epoch, a, o)
		}
	}
}

func TestDeterministicSyntheticContentionGame(t *testing.T) {
	const shared = uint64(1_500_000_000)
	var c Controller
	var shapedWeak, baselineWeak, shapedAggregate, baselineAggregate uint64
	var actions int
	for epoch := uint64(1); epoch <= 40; epoch++ {
		up, down := game(shared, 2_000_000_000, 2_000_000_000, c.limit)
		o := sample(epoch, up, down, 2_000_000_000, 2_000_000_000)
		if c.limit != 0 {
			o.RTTUS = [2]uint64{3_200, 3_200}
		}
		a := c.Step(o)
		if a.LimitBps > 0 {
			actions++
		}
		if epoch > 8 {
			shapedWeak += down
			shapedAggregate += up + down
			bu, bd := game(shared, 2_000_000_000, 2_000_000_000, 0)
			baselineWeak += bd
			baselineAggregate += bu + bd
		}
	}
	if actions == 0 || shapedWeak <= baselineWeak*3 || shapedAggregate < baselineAggregate*9/10 {
		t.Fatalf("no synthetic fairness improvement: actions=%d weak=%d baseline=%d total=%d baseline=%d", actions, shapedWeak, baselineWeak, shapedAggregate, baselineAggregate)
	}
	// With reverse demand removed, the cap must be released so the active
	// direction can again use its measured one-way capacity.
	for epoch := uint64(41); epoch <= 43; epoch++ {
		up, down := game(shared, 2_000_000_000, 30_000_000, c.limit)
		o := sample(epoch, up, down, 2_000_000_000, 30_000_000)
		o.RTTUS = [2]uint64{3_200, 3_200}
		c.Step(o)
	}
	if c.limit != 0 {
		t.Fatalf("cap persisted after one-way demand: %d", c.limit)
	}
}

// game is a deliberately simple, deterministic contention adversary. Its
// 85/15 split is synthetic and has no claim to model a particular radio.
func game(shared, upDemand, downDemand, upCap uint64) (uint64, uint64) {
	if upDemand+downDemand <= shared {
		return upDemand, downDemand
	}
	if upCap == 0 {
		up := min(upDemand, shared*85/100)
		return up, min(downDemand, shared-up)
	}
	up := min(upDemand, upCap)
	return up, min(downDemand, shared-up)
}
