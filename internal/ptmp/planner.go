// Package ptmp implements WantasticMesh's deterministic PTMP airtime planner.
// It computes relative per-station scheduler weights; the Linux adapter asks
// the kernel/firmware scheduler to enforce them.
package ptmp

import (
	"math"
	"math/bits"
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
	Interface                string
	IfIndex                  int
	AssocBootNS              uint64
	ConnectedSeconds         uint32
	RXBytesBits, TXBytesBits uint8
	MAC                      [6]byte
	SignalDBm                int8
	InactiveMs               uint32
	RXRate100Kbps            uint32
	TXRate100Kbps            uint32
	RXBytes                  uint64
	TXBytes                  uint64
	TXPackets                uint32
	TXRetries                uint32
	TXFailed                 uint32
	RXDurationUS             uint64
	TXDurationUS             uint64
	CurrentWeight            uint16
	HaveBytes                bool
	HaveTXPackets            bool
	HaveRetries              bool
	HaveFailed               bool
	HaveDuration             bool
	HaveWeight               bool
	Priority                 uint16 // 256 is neutral; zero is treated as neutral
}

// Allocation is the exact result to apply for one station.
type Allocation struct {
	Interface                    string
	IfIndex                      int
	MAC                          [6]byte
	Weight                       uint16
	OldWeight                    uint16
	HaveOldWeight                bool
	Active                       bool
	Demand                       uint32
	Efficiency                   uint32
	TXBytes, RXBytes             uint64 // traffic in the validated planning interval
	TXRate100Kbps, RXRate100Kbps uint32
	EfficiencySource             string
	EfficiencyRate100Kbps        uint32
	Reliability                  uint32
}

type key struct {
	iface string
	mac   [6]byte
}

// Take byte-counter rollovers only when both reads have the same known
// 32-bit width. A small backward step, or a change of width, starts a new
// interval. Zero width preserves older monotonic snapshots.
func byteProgress(before, now uint64, oldWidth, width uint8) (uint64, bool) {
	if oldWidth != width || (width == 32 && max(before, now) > math.MaxUint32) {
		return 0, false
	}
	if now >= before {
		return now - before, true
	}
	if width == 32 && before-now > 1<<31 {
		return 1<<32 - before + now, true
	}
	return 0, false
}

type trafficEpoch struct {
	txBytes, rxBytes uint64
	durationUS       uint64
	airRate, phyRate uint32
}

// Read TX and RX over the same station generation. Use measured airtime
// only when every direction which carried bytes also reported airtime.
func epochTraffic(p, s Sample) trafficEpoch {
	e := trafficEpoch{phyRate: phyRate(s)}
	tx, txOK := byteProgress(p.TXBytes, s.TXBytes, p.TXBytesBits, s.TXBytesBits)
	rx, rxOK := byteProgress(p.RXBytes, s.RXBytes, p.RXBytesBits, s.RXBytesBits)
	if p.HaveBytes && s.HaveBytes && txOK && rxOK && tx <= math.MaxUint64-rx {
		e.txBytes, e.rxBytes = tx, rx
		if tx+rx > 0 {
			e.phyRate = trafficPHY(tx, rx, s.TXRate100Kbps, s.RXRate100Kbps)
		}
	}
	if !p.HaveDuration || !s.HaveDuration || s.TXDurationUS < p.TXDurationUS || s.RXDurationUS < p.RXDurationUS {
		return e
	}
	txUS, rxUS := s.TXDurationUS-p.TXDurationUS, s.RXDurationUS-p.RXDurationUS
	if txUS > math.MaxUint64-rxUS {
		return e
	}
	e.durationUS = txUS + rxUS
	bytes := e.txBytes + e.rxBytes
	if bytes == 0 || e.durationUS < 1000 || (tx > 0 && txUS == 0) || (rx > 0 && rxUS == 0) {
		return e
	}
	// bytes * 80 / microseconds is in 100-kbit/s units.
	hi, lo := bits.Mul64(bytes, 80)
	if hi >= e.durationUS {
		e.airRate = math.MaxUint32
	} else {
		rate, _ := bits.Div64(hi, lo, e.durationUS)
		e.airRate = uint32(min(rate, uint64(math.MaxUint32)))
	}
	return e
}

// trafficPHY estimates the PHY rate for the observed byte mix. Sending B
// bytes in both directions costs tx/txRate + rx/rxRate units of airtime.
// Callers supply a nonempty interval with no overflow in tx+rx.
func trafficPHY(tx, rx uint64, txRate, rxRate uint32) uint32 {
	if rx == 0 {
		return txRate
	}
	if tx == 0 {
		return rxRate
	}
	if txRate == 0 || rxRate == 0 {
		return 0
	}
	// Scale only very large byte deltas so the sum of byte-rate products
	// fits in 64 bits. This retains the leading 32 bits of the byte mix.
	if shift := bits.Len64(tx+rx) - 32; shift > 0 {
		tx >>= shift
		rx >>= shift
	}
	cost := tx*uint64(rxRate) + rx*uint64(txRate)
	hi, lo := bits.Mul64(tx+rx, uint64(txRate)*uint64(rxRate))
	rate, _ := bits.Div64(hi, lo, cost)
	return uint32(rate)
}

func phyRate(s Sample) uint32 {
	if s.RXRate100Kbps == 0 || s.TXRate100Kbps == 0 {
		return max(s.RXRate100Kbps, s.TXRate100Kbps)
	}
	return uint32((uint64(s.RXRate100Kbps) + uint64(s.TXRate100Kbps)) / 2)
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

// Plan computes bounded relative airtime weights per AP interface. It rewards active,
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
		s       Sample
		a       Allocation
		airRate uint32
		phyRate uint32
		raw     uint64
	}
	rows := make([]row, 0, len(current))
	rawSum := make(map[string]uint64)
	type capacity struct {
		active, measured       int
		fastestAir, fastestPHY uint32
	}
	capacities := make(map[string]capacity)
	for _, s := range current {
		p, havePrev := prev[key{s.Interface, s.MAC}]
		havePrev = havePrev && s.IfIndex == p.IfIndex && s.AssocBootNS == p.AssocBootNS && s.ConnectedSeconds >= p.ConnectedSeconds
		e := trafficEpoch{phyRate: phyRate(s)}
		if havePrev {
			e = epochTraffic(p, s)
		}
		bytesDelta := e.txBytes + e.rxBytes
		active := s.InactiveMs <= cfg.IdleAfterMs || bytesDelta > 0 || e.durationUS > 0

		demand := uint32(256)
		if bytesDelta > 0 {
			demand += clamp32(uint32(min64(bytesDelta/4096, 768)), 0, 768)
		} else if s.InactiveMs <= 250 {
			demand = 512
		}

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
		old := s.CurrentWeight
		if !s.HaveWeight || old == 0 {
			old = cfg.BaseWeight
		}
		a := Allocation{Interface: s.Interface, IfIndex: s.IfIndex, MAC: s.MAC,
			OldWeight: old, HaveOldWeight: s.HaveWeight && s.CurrentWeight != 0, Active: active,
			Demand: demand, Reliability: reliability, TXBytes: e.txBytes, RXBytes: e.rxBytes,
			TXRate100Kbps: s.TXRate100Kbps, RXRate100Kbps: s.RXRate100Kbps}
		rows = append(rows, row{s: s, a: a, airRate: e.airRate, phyRate: e.phyRate})
		if active {
			c := capacities[s.Interface]
			c.active++
			c.fastestPHY = max(c.fastestPHY, e.phyRate)
			if e.airRate > 0 {
				c.measured++
				c.fastestAir = max(c.fastestAir, e.airRate)
			}
			capacities[s.Interface] = c
		}
	}

	// Compare like with like: MCS-derived PHY and delivered bytes per
	// airtime include different overhead. A mixed-visibility AP uses PHY
	// for the whole active cohort until every peer has usable airtime.
	for i := range rows {
		r := &rows[i]
		c := capacities[r.s.Interface]
		rate, fastest, source := r.phyRate, c.fastestPHY, "phy"
		if c.active > 0 && c.active == c.measured {
			rate, fastest, source = r.airRate, c.fastestAir, "bytes_per_airtime"
		}
		// A faster peer can gain up to half a neutral weight from rate
		// alone. Demand, reliability, priority and RSSI apply separately.
		efficiency := uint32(320)
		if rate > 0 && fastest > 0 {
			efficiency = 256 + uint32(128*uint64(min(rate, fastest))/uint64(fastest))
		} else {
			rate, source = 0, "unavailable"
		}
		switch {
		case r.s.SignalDBm >= -55 && r.s.SignalDBm < 0:
			efficiency += 64
		case r.s.SignalDBm < -78:
			efficiency -= 64
		}
		r.a.Efficiency, r.a.EfficiencySource, r.a.EfficiencyRate100Kbps = efficiency, source, rate
		priority := uint64(r.s.Priority)
		if priority == 0 {
			priority = 256
		}
		r.raw = max(1, uint64(r.a.Demand)*uint64(efficiency)*uint64(r.a.Reliability)*priority/(256*1024*256))
		if r.a.Active {
			rawSum[r.s.Interface] += r.raw
		}
	}

	for i := range rows {
		iface := rows[i].a.Interface
		budget := uint64(cfg.BaseWeight) * uint64(capacities[iface].active)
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
