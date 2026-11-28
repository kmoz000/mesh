package sim

import (
	"errors"
	"sort"
)

// ClientPathConfig is a synthetic, virtual-time packet path. All times are
// integer microseconds; Mbps is bits per microsecond. No value is calibrated
// to QSDK hardware by this model.
type ClientPathConfig struct {
	Seed              int64 `json:"seed"`
	TrafficDurationUS int64 `json:"traffic_duration_us"`
	PacketIntervalUS  int64 `json:"packet_interval_us"`
	HandoffAtUS       int64 `json:"handoff_at_us"`
	RoamPauseUS       int64 `json:"roam_pause_us"`
	PerHopDelayUS     int64 `json:"per_hop_delay_us"`
	JitterUS          int64 `json:"jitter_us"`
	PacketBytes       int64 `json:"packet_bytes"`
	CapacityMbps      int64 `json:"capacity_mbps"`
	QueuePackets      int   `json:"queue_packets"`
	RoamBufferPackets int   `json:"roam_buffer_packets"`
}

func DefaultClientPathConfig() ClientPathConfig {
	return ClientPathConfig{
		Seed: 20261128, TrafficDurationUS: 2_000_000,
		PacketIntervalUS: 10_000, HandoffAtUS: 1_000_000,
		RoamPauseUS: 80_000, PerHopDelayUS: 1_000, JitterUS: 100,
		PacketBytes: 1500, CapacityMbps: 1000,
		QueuePackets: 64, RoamBufferPackets: 64,
	}
}

type ClientPathPacket struct {
	Sequence   int    `json:"sequence"`
	EmittedUS  int64  `json:"emitted_us"`
	ArrivalUS  int64  `json:"arrival_us,omitempty"`
	LatencyUS  int64  `json:"latency_us,omitempty"`
	Hops       int    `json:"hops"`
	Phase      string `json:"phase"`
	DropReason string `json:"drop_reason,omitempty"`
}

type ClientPathSummary struct {
	Generated int   `json:"generated"`
	Delivered int   `json:"delivered"`
	Dropped   int   `json:"dropped"`
	MinUS     int64 `json:"min_us,omitempty"`
	P50US     int64 `json:"p50_us,omitempty"`
	P95US     int64 `json:"p95_us,omitempty"`
	P99US     int64 `json:"p99_us,omitempty"`
	MaxUS     int64 `json:"max_us,omitempty"`
}

type ClientPathResult struct {
	Synthetic bool               `json:"synthetic"`
	Model     string             `json:"model"`
	Config    ClientPathConfig   `json:"config"`
	OneHop    ClientPathSummary  `json:"one_hop"`
	Handoff   ClientPathSummary  `json:"handoff"`
	TwoHop    ClientPathSummary  `json:"two_hop"`
	Total     ClientPathSummary  `json:"total"`
	Packets   []ClientPathPacket `json:"packets"`
}

type clientPathRNG struct{ state uint64 }

func (r *clientPathRNG) next() uint64 {
	r.state ^= r.state << 13
	r.state ^= r.state >> 7
	r.state ^= r.state << 17
	return r.state
}

func (r *clientPathRNG) jitter(max int64) int64 {
	if max == 0 {
		return 0
	}
	return int64(r.next()%uint64(2*max+1)) - max
}

// clientPathHop is a finite FIFO. The completion times remain ordered, so
// counting outstanding packets at each arrival gives an explicit queue bound.
type clientPathHop struct {
	departures []int64
	busyUntil  int64
}

func (h *clientPathHop) send(at, service, delay int64, capacity int, rng *clientPathRNG, jitter int64) (int64, bool) {
	for len(h.departures) > 0 && h.departures[0] <= at {
		h.departures = h.departures[1:]
	}
	if len(h.departures) >= capacity {
		return 0, false
	}
	start := at
	if h.busyUntil > start {
		start = h.busyUntil
	}
	finish := start + service
	h.busyUntil = finish
	h.departures = append(h.departures, finish)
	return finish + delay + rng.jitter(jitter), true
}

func validateClientPathConfig(c ClientPathConfig) error {
	if c.TrafficDurationUS <= 0 || c.PacketIntervalUS <= 0 ||
		c.HandoffAtUS <= 0 || c.HandoffAtUS >= c.TrafficDurationUS ||
		c.RoamPauseUS < 0 || c.RoamPauseUS >= c.TrafficDurationUS-c.HandoffAtUS ||
		c.PerHopDelayUS <= 0 || c.JitterUS < 0 || c.JitterUS > c.PerHopDelayUS ||
		c.PacketBytes <= 0 || c.CapacityMbps <= 0 || c.QueuePackets <= 0 ||
		c.RoamBufferPackets < 0 {
		return errors.New("invalid synthetic client-path configuration")
	}
	if c.TrafficDurationUS > 3_600_000_000 || c.PacketIntervalUS > 3_600_000_000 ||
		(c.TrafficDurationUS+c.PacketIntervalUS-1)/c.PacketIntervalUS > 100_000 {
		return errors.New("synthetic client-path packet count exceeds 100000")
	}
	if c.PerHopDelayUS > 1_000_000_000 || c.PacketBytes > 1_000_000 || c.CapacityMbps > 1_000_000 {
		return errors.New("synthetic client-path parameter exceeds bound")
	}
	return nil
}

type twoHopArrival struct {
	index int
	at    int64
}

// RunClientPath models a client sending packets first to a root AP (one hop),
// then through a relay AP (two hops). Packets generated during the configured
// roaming pause wait in a finite client buffer, then use the two-hop path.
// Hop service, finite queues and seeded propagation jitter run in virtual
// time. There is no RF association, 802.11 airtime or real client traffic.
func RunClientPath(c ClientPathConfig) (ClientPathResult, error) {
	if err := validateClientPathConfig(c); err != nil {
		return ClientPathResult{}, err
	}
	count := int((c.TrafficDurationUS + c.PacketIntervalUS - 1) / c.PacketIntervalUS)
	r := ClientPathResult{
		Synthetic: true,
		Model:     "virtual-time client FIFO, finite hop queues, seeded propagation jitter and buffered roaming pause; not measured T2 performance",
		Config:    c,
		Packets:   make([]ClientPathPacket, count),
	}
	seed := uint64(c.Seed)
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	rng := clientPathRNG{state: seed}
	service := (c.PacketBytes*8 + c.CapacityMbps - 1) / c.CapacityMbps
	if service < 1 {
		service = 1
	}
	var first, second clientPathHop
	pending := make([]twoHopArrival, 0, count/2)
	roamBuffered := 0
	resume := c.HandoffAtUS + c.RoamPauseUS
	for i := 0; i < count; i++ {
		emitted := int64(i) * c.PacketIntervalUS
		pkt := &r.Packets[i]
		pkt.Sequence, pkt.EmittedUS = i+1, emitted
		at := emitted
		switch {
		case emitted < c.HandoffAtUS:
			pkt.Phase, pkt.Hops = "one_hop", 1
		case emitted < resume:
			pkt.Phase, pkt.Hops = "handoff", 2
			if roamBuffered >= c.RoamBufferPackets {
				pkt.DropReason = "roam_buffer_full"
				continue
			}
			roamBuffered++
			at = resume
		default:
			pkt.Phase, pkt.Hops = "two_hop", 2
		}
		arrival, ok := first.send(at, service, c.PerHopDelayUS, c.QueuePackets, &rng, c.JitterUS)
		if !ok {
			pkt.DropReason = "hop_1_queue_full"
			continue
		}
		if pkt.Hops == 1 {
			pkt.ArrivalUS, pkt.LatencyUS = arrival, arrival-emitted
		} else {
			pending = append(pending, twoHopArrival{index: i, at: arrival})
		}
	}
	// Jitter can reorder arrivals at hop two. Sorting here gives the relay
	// queue its actual virtual-time arrival order, with sequence as a tie break.
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].at == pending[j].at {
			return pending[i].index < pending[j].index
		}
		return pending[i].at < pending[j].at
	})
	for _, next := range pending {
		pkt := &r.Packets[next.index]
		arrival, ok := second.send(next.at, service, c.PerHopDelayUS, c.QueuePackets, &rng, c.JitterUS)
		if !ok {
			pkt.DropReason = "hop_2_queue_full"
			continue
		}
		pkt.ArrivalUS, pkt.LatencyUS = arrival, arrival-pkt.EmittedUS
	}
	r.OneHop = summarizeClientPath(r.Packets, "one_hop")
	r.Handoff = summarizeClientPath(r.Packets, "handoff")
	r.TwoHop = summarizeClientPath(r.Packets, "two_hop")
	r.Total = summarizeClientPath(r.Packets, "")
	return r, nil
}

func summarizeClientPath(packets []ClientPathPacket, phase string) ClientPathSummary {
	var s ClientPathSummary
	latencies := make([]int64, 0, len(packets))
	for _, pkt := range packets {
		if phase != "" && pkt.Phase != phase {
			continue
		}
		s.Generated++
		if pkt.DropReason != "" {
			s.Dropped++
			continue
		}
		s.Delivered++
		latencies = append(latencies, pkt.LatencyUS)
	}
	if len(latencies) == 0 {
		return s
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	s.MinUS = latencies[0]
	s.P50US = latencies[(len(latencies)*50+99)/100-1]
	s.P95US = latencies[(len(latencies)*95+99)/100-1]
	s.P99US = latencies[(len(latencies)*99+99)/100-1]
	s.MaxUS = latencies[len(latencies)-1]
	return s
}
