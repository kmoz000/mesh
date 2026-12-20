// Package fairness contains a deterministic, actuator-free backhaul egress
// planner. A caller must prove source binding, measurement freshness, and
// qdisc ownership before applying an Action to a real interface.
package fairness

import "math/bits"

type Direction uint8

const (
	Uplink      Direction = iota // relay to root
	Downlink                     // root to relay
	NoDirection Direction = 255
)

// Observation describes one simultaneous traffic epoch. Capacity is measured
// in a separate-direction trial on the current path, while demand and goodput
// refer to this epoch. All rates are bits/second and RTTs are microseconds.
// The caller supplies independent source/path verification, not PHY estimates.
type Observation struct {
	Epoch       uint64
	PathID      string
	SourceBound bool
	Fresh       bool
	Capacity    [2]uint64
	Demand      [2]uint64
	Goodput     [2]uint64
	BaseRTTUS   [2]uint64
	RTTUS       [2]uint64
	LossPPM     [2]uint32
}

// Action is the desired complete state: LimitBps == 0 requests removal of
// this controller's own egress cap. It never authorizes replacing another
// qdisc or touching the management interface.
type Action struct {
	Direction Direction
	LimitBps  uint64
	Reason    string
}

// Controller keeps only bounded integer state. Its ratios are generic safety
// and stability margins, not Wi-Fi generation, channel-width or T2 constants.
type Controller struct {
	seen      bool
	epoch     uint64
	path      string
	pressure  uint8
	candidate Direction
	quiet     uint8
	cooldown  uint8
	direction Direction
	limit     uint64
	baseline  uint64
	baseRTT   [2]uint64
	baseLoss  [2]uint32
	capacity  [2]uint64
}

func (c *Controller) Step(o Observation) Action {
	if !valid(o) || (c.seen && o.Epoch <= c.epoch) {
		c.reset()
		return Action{Direction: NoDirection, Reason: "missing_or_stale_evidence"}
	}
	if c.seen && o.PathID != c.path {
		c.reset()
		c.seen, c.epoch, c.path, c.capacity = true, o.Epoch, o.PathID, o.Capacity
		return Action{Direction: NoDirection, Reason: "path_changed"}
	}
	if c.seen && (materialChange(c.capacity[0], o.Capacity[0]) ||
		materialChange(c.capacity[1], o.Capacity[1])) {
		c.release()
		c.epoch, c.capacity = o.Epoch, o.Capacity
		return Action{Direction: NoDirection, Reason: "capacity_changed"}
	}
	c.seen, c.epoch, c.path = true, o.Epoch, o.PathID
	c.capacity = o.Capacity
	if c.limit > 0 {
		if c.limit > o.Capacity[c.direction] {
			c.release()
			return Action{Direction: NoDirection, Reason: "capacity_below_cap"}
		}
		if regressed(o, c.baseline, c.baseRTT, c.baseLoss) {
			c.release()
			return Action{Direction: NoDirection, Reason: "rollback_regression"}
		}
		if o.Demand[0] < o.Capacity[0]/3 || o.Demand[1] < o.Capacity[1]/3 ||
			allDemandMet(o) {
			c.quiet++
			if c.quiet >= 2 {
				c.release()
				return Action{Direction: NoDirection, Reason: "contention_cleared"}
			}
		} else {
			c.quiet = 0
		}
		if dominant(o) == c.direction && pressure(o, c.direction) {
			target := fairTarget(o, c.direction)
			if target < c.limit*85/100 {
				step := c.limit * 75 / 100
				if target > step {
					step = target
				}
				if step > 0 && step < c.limit {
					c.limit = step
					return Action{c.direction, c.limit, "tighten_after_measurement"}
				}
			}
		}
		return Action{c.direction, c.limit, "hold"}
	}
	if c.cooldown > 0 {
		c.cooldown--
		return Action{Direction: NoDirection, Reason: "cooldown"}
	}
	d := dominant(o)
	if d == NoDirection || !pressure(o, d) {
		c.pressure = 0
		c.candidate = NoDirection
		return Action{Direction: NoDirection, Reason: "no_sustained_contention"}
	}
	if d != c.candidate {
		c.candidate, c.pressure = d, 1
	} else if c.pressure < 3 {
		c.pressure++
	}
	if c.pressure < 3 {
		return Action{Direction: NoDirection, Reason: "observe_contention"}
	}
	target := fairTarget(o, d)
	limit := o.Goodput[d] * 75 / 100
	if target > limit {
		limit = target
	}
	if limit > o.Capacity[d] {
		limit = o.Capacity[d]
	}
	if limit == 0 || limit >= o.Goodput[d]*90/100 {
		return Action{Direction: NoDirection, Reason: "insufficient_safe_headroom"}
	}
	c.direction, c.limit = d, limit
	c.baseline = o.Goodput[0] + o.Goodput[1]
	c.baseRTT, c.baseLoss = o.RTTUS, o.LossPPM
	c.pressure, c.candidate = 0, NoDirection
	return Action{d, limit, "trial_cap"}
}

func allDemandMet(o Observation) bool {
	for i := range o.Demand {
		want := o.Demand[i]
		if want > o.Capacity[i] {
			want = o.Capacity[i]
		}
		if o.Goodput[i] < want*9/10 {
			return false
		}
	}
	return true
}

func (c *Controller) reset() { *c = Controller{} }

func (c *Controller) release() {
	c.limit, c.pressure, c.quiet = 0, 0, 0
	c.direction, c.candidate, c.cooldown = NoDirection, NoDirection, 3
}

func valid(o Observation) bool {
	if !o.Fresh || !o.SourceBound || o.PathID == "" || o.Epoch == 0 {
		return false
	}
	for i := range o.Capacity {
		if o.Capacity[i] == 0 || o.Capacity[i] > 1_000_000_000_000 ||
			o.BaseRTTUS[i] == 0 || o.BaseRTTUS[i] > 1_000_000_000 ||
			o.RTTUS[i] == 0 || o.RTTUS[i] > 1_000_000_000 ||
			o.LossPPM[i] > 1_000_000 || o.Goodput[i] > o.Capacity[i]*2 {
			return false
		}
	}
	return true
}

func dominant(o Observation) Direction {
	if o.Goodput[0] == 0 || o.Goodput[1] == 0 {
		return NoDirection
	}
	// Normalizing by separately measured capacity avoids preferring a faster
	// radio merely because it has a higher absolute goodput.
	u := mulDiv(o.Goodput[0], 1_000_000, o.Capacity[0])
	d := mulDiv(o.Goodput[1], 1_000_000, o.Capacity[1])
	if u > d*3/2 {
		return Uplink
	}
	if d > u*3/2 {
		return Downlink
	}
	return NoDirection
}

func pressure(o Observation, d Direction) bool {
	if d == NoDirection {
		return false
	}
	other := 1 - int(d)
	if o.Demand[d] < o.Capacity[d]/3 || o.Demand[other] < o.Capacity[other]/3 {
		return false
	}
	want := o.Demand[other]
	if want > o.Capacity[other] {
		want = o.Capacity[other]
	}
	if o.Goodput[other] >= want*3/4 {
		return false
	}
	// Require independent congestion evidence so an asymmetric application
	// cannot trigger a cap solely from rate imbalance.
	return o.RTTUS[other] > o.BaseRTTUS[other]*3/2 || o.LossPPM[other] > 5_000
}

func fairTarget(o Observation, d Direction) uint64 {
	// Current aggregate is measured, not derived from PHY rate. Proportional
	// max-min allocation is clipped to the source's offered demand/capacity.
	total := o.Goodput[0] + o.Goodput[1]
	denom := o.Capacity[0] + o.Capacity[1]
	if denom == 0 {
		return 0
	}
	target := mulDiv(total, o.Capacity[d], denom)
	if target > o.Demand[d] {
		target = o.Demand[d]
	}
	if target > o.Capacity[d] {
		target = o.Capacity[d]
	}
	return target
}

func mulDiv(a, b, divisor uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	q, _ := bits.Div64(hi, lo, divisor)
	return q
}

func materialChange(before, after uint64) bool {
	return before > 0 && (after < before*9/10 || after > before*11/10)
}

func regressed(o Observation, baseline uint64, rtt [2]uint64, loss [2]uint32) bool {
	if o.Goodput[0]+o.Goodput[1] < baseline*9/10 {
		return true
	}
	for i := range o.RTTUS {
		if o.RTTUS[i] > rtt[i]*6/5 || o.LossPPM[i] > loss[i]+20_000 {
			return true
		}
	}
	return false
}
