// Package ptmp implements WantasticMesh's deterministic PTMP airtime planner.
// It computes relative per-station scheduler weights; the Linux adapter asks
// the kernel/firmware scheduler to enforce them.
package ptmp

import (
	"sort"
)

const MaxStations = 512

// Config bounds and stabilizes one planning epoch.
type Config struct {
	BaseWeight    uint16
	MinWeight     uint16
	MaxWeight     uint16
	IdleAfterMs   uint32
	HysteresisPct uint16
	MaxStepPct    uint16
}

func (c Config) normalized() Config {
	if c.BaseWeight == 0 {
		c.BaseWeight = 256
	}
	if c.MinWeight == 0 {
		c.MinWeight = 64
	}
	if c.MaxWeight == 0 {
		c.MaxWeight = 1024
	}
	if c.MaxWeight < c.MinWeight {
		c.MaxWeight = c.MinWeight
	}
	if c.BaseWeight < c.MinWeight {
		c.BaseWeight = c.MinWeight
	}
	if c.BaseWeight > c.MaxWeight {
		c.BaseWeight = c.MaxWeight
	}
	if c.IdleAfterMs == 0 {
		c.IdleAfterMs = 5000
	}
	if c.HysteresisPct == 0 {
		c.HysteresisPct = 8
	}
	if c.MaxStepPct == 0 {
		c.MaxStepPct = 25
	}
	return c
}

// Sample is a bounded station snapshot. Counters are cumulative kernel values.
type Sample struct {
	Interface     string
	IfIndex       int
	MAC           [6]byte
	SignalDBm     int8
	InactiveMs    uint32
	RXRate100Kbps uint32
	TXRate100Kbps uint32
	RXBytes       uint64
	TXBytes       uint64
	TXPackets     uint32
	TXRetries     uint32
	TXFailed      uint32
	RXDurationUS  uint64
	TXDurationUS  uint64
	CurrentWeight uint16
	HaveBytes     bool
	HaveTXPackets bool
	HaveRetries   bool
	HaveFailed    bool
	HaveDuration  bool
	HaveWeight    bool
	Priority      uint16 // 256 is neutral; zero is treated as neutral
}

// Allocation is the exact result to apply for one station.
type Allocation struct {
	Interface     string
	IfIndex       int
	MAC           [6]byte
	Weight        uint16
	OldWeight     uint16
	HaveOldWeight bool
	Active        bool
	Demand        uint32
	Efficiency    uint32
	Reliability   uint32
}

type key struct {
	iface string
	mac   [6]byte
}

func delta64(now, before uint64) uint64 {
	if now < before {
		return 0
	}
	return now - before
}

func delta32(now, before uint32) uint32 {
	if now < before {
		return 0
	}
	return now - before
}

func clamp32(v, lo, hi uint32) uint32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Plan computes stable proportional-fair scheduler weights. It rewards active,
// efficient links, penalizes retry-heavy links, preserves a starvation floor,
// and rate-limits every change. Results are sorted for deterministic actuation.
func Plan(previous, current []Sample, cfg Config) []Allocation {
	cfg = cfg.normalized()
	if len(current) > MaxStations {
		current = current[:MaxStations]
	}
	prev := make(map[key]Sample, len(previous))
	for _, s := range previous {
		prev[key{s.Interface, s.MAC}] = s
	}
	type row struct {
		s   Sample
		a   Allocation
		raw uint64
	}
	rows := make([]row, 0, len(current))
	rawSum := make(map[string]uint64)
	activeCount := make(map[string]int)
	for _, s := range current {
		p, havePrev := prev[key{s.Interface, s.MAC}]
		bytesDelta := uint64(0)
		if havePrev && s.HaveBytes && p.HaveBytes {
			bytesDelta = delta64(s.RXBytes, p.RXBytes) + delta64(s.TXBytes, p.TXBytes)
		}
		durationDelta := uint64(0)
		if havePrev && s.HaveDuration && p.HaveDuration {
			durationDelta = delta64(s.RXDurationUS, p.RXDurationUS) + delta64(s.TXDurationUS, p.TXDurationUS)
		}
		active := s.InactiveMs <= cfg.IdleAfterMs || bytesDelta > 0 || durationDelta > 0

		demand := uint32(256)
		if bytesDelta > 0 {
			demand += clamp32(uint32(min64(bytesDelta/4096, 768)), 0, 768)
		} else if s.InactiveMs <= 250 {
			demand = 512
		}

		rate := s.TXRate100Kbps
		if s.RXRate100Kbps > 0 {
			if rate == 0 {
				rate = s.RXRate100Kbps
			} else {
				rate = (rate + s.RXRate100Kbps) / 2
			}
		}
		efficiency := uint32(192)
		if rate > 0 {
			efficiency = 128 + clamp32(rate/8, 0, 256)
		}
		if s.SignalDBm != 0 {
			switch {
			case s.SignalDBm >= -55:
				efficiency += 64
			case s.SignalDBm < -78:
				if efficiency > 64 {
					efficiency -= 64
				}
			}
		}
		efficiency = clamp32(efficiency, 64, 448)

		reliability := uint32(1024)
		if havePrev && s.HaveTXPackets && p.HaveTXPackets {
			packets := delta32(s.TXPackets, p.TXPackets)
			retries := uint32(0)
			if s.HaveRetries && p.HaveRetries {
				retries = delta32(s.TXRetries, p.TXRetries)
			}
			attempts := uint64(packets) + uint64(retries)
			penalty := uint32(0)
			if attempts > 0 {
				penalty = uint32(uint64(retries) * 512 / attempts)
			}
			if s.HaveFailed && p.HaveFailed && packets > 0 {
				failed := delta32(s.TXFailed, p.TXFailed)
				penalty += uint32(min64(uint64(failed)*512/uint64(packets), 256))
			}
			reliability = 1024 - clamp32(penalty, 0, 640)
		}
		priority := uint64(s.Priority)
		if priority == 0 {
			priority = 256
		}
		raw := uint64(demand) * uint64(efficiency) * uint64(reliability) * priority / (256 * 1024 * 256)
		if raw == 0 {
			raw = 1
		}
		old := s.CurrentWeight
		if !s.HaveWeight || old == 0 {
			old = cfg.BaseWeight
		}
		a := Allocation{Interface: s.Interface, IfIndex: s.IfIndex, MAC: s.MAC,
			OldWeight: old, HaveOldWeight: s.HaveWeight && s.CurrentWeight != 0, Active: active,
			Demand: demand, Efficiency: efficiency, Reliability: reliability}
		rows = append(rows, row{s: s, a: a, raw: raw})
		if active {
			rawSum[s.Interface] += raw
			activeCount[s.Interface]++
		}
	}

	for i := range rows {
		iface := rows[i].a.Interface
		budget := uint64(cfg.BaseWeight) * uint64(activeCount[iface])
		target := uint32(cfg.MinWeight)
		if rows[i].a.Active && rawSum[iface] > 0 {
			target = uint32(rows[i].raw * budget / rawSum[iface])
			target = clamp32(target, uint32(cfg.MinWeight), uint32(cfg.MaxWeight))
		}
		old := uint32(rows[i].a.OldWeight)
		threshold := old * uint32(cfg.HysteresisPct) / 100
		if threshold < 8 {
			threshold = 8
		}
		diff := target
		if target >= old {
			diff = target - old
		} else {
			diff = old - target
		}
		if diff <= threshold {
			target = old
		} else {
			step := old * uint32(cfg.MaxStepPct) / 100
			if step < 8 {
				step = 8
			}
			if target > old+step {
				target = old + step
			} else if old > target+step {
				target = old - step
			}
		}
		rows[i].a.Weight = uint16(clamp32(target, uint32(cfg.MinWeight), uint32(cfg.MaxWeight)))
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].a.Interface != rows[j].a.Interface {
			return rows[i].a.Interface < rows[j].a.Interface
		}
		return string(rows[i].a.MAC[:]) < string(rows[j].a.MAC[:])
	})
	out := make([]Allocation, len(rows))
	for i := range rows {
		out[i] = rows[i].a
	}
	return out
}

func min64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}
