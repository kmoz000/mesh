package sim

import (
	"errors"
	"sort"
)

// RoamGame is a virtual-time packet experiment. Radio capabilities identify
// valid scenarios; all capacities and event times are explicit assumptions.
// It does not simulate association, RF contention, or a QSDK driver.
type RoamGame struct {
	Name             string     `json:"name"`
	Seed             int64      `json:"seed"`
	Client           RoamClient `json:"client"`
	Event            string     `json:"event"` // roam or link_loss
	Before           RoamPath   `json:"before"`
	After            RoamPath   `json:"after"`
	ActiveLinks      int        `json:"active_links"`
	SurvivingLinks   int        `json:"surviving_links"`
	DurationUS       int64      `json:"duration_us"`
	EventAtUS        int64      `json:"event_at_us"`
	RecoveryUS       int64      `json:"recovery_us"`
	PacketIntervalUS int64      `json:"packet_interval_us"`
	PacketBytes      int64      `json:"packet_bytes"`
	QueuePackets     int        `json:"queue_packets"`
	BufferPackets    int        `json:"buffer_packets"`
	JitterUS         int64      `json:"jitter_us"`
}

type RoamClient struct {
	WiFiGeneration int  `json:"wifi_generation"`
	Radios         int  `json:"radios"`
	MLO            bool `json:"mlo"`
}

type roamArrival struct {
	index int
	at    int64
}

// RoamPath lists one or more synthetic forwarding hops. Capacity and delay
// are per hop and are inputs, never inferred from Wi-Fi generation or width.
type RoamPath struct {
	CapacityMbps []int64 `json:"capacity_mbps"`
	DelayUS      []int64 `json:"delay_us"`
}

type RoamGameResult struct {
	Synthetic            bool               `json:"synthetic"`
	Model                string             `json:"model"`
	Scenario             RoamGame           `json:"scenario"`
	EffectivePauseUS     int64              `json:"effective_pause_us"`
	ObservedTrafficGapUS int64              `json:"observed_traffic_gap_us"`
	ExcessTrafficGapUS   int64              `json:"excess_traffic_gap_us"`
	Before               ClientPathSummary  `json:"before"`
	Handoff              ClientPathSummary  `json:"handoff"`
	After                ClientPathSummary  `json:"after"`
	Total                ClientPathSummary  `json:"total"`
	Packets              []ClientPathPacket `json:"packets,omitempty"`
}

func validateRoamGame(g RoamGame) error {
	if g.Name == "" || (g.Event != "roam" && g.Event != "link_loss") ||
		(g.Client.WiFiGeneration != 6 && g.Client.WiFiGeneration != 7) ||
		g.Client.Radios < 1 || g.Client.Radios > 16 ||
		g.DurationUS <= 0 || g.DurationUS > 3_600_000_000 ||
		g.EventAtUS <= 0 || g.EventAtUS >= g.DurationUS ||
		g.RecoveryUS < 0 || g.RecoveryUS >= g.DurationUS-g.EventAtUS ||
		g.PacketIntervalUS <= 0 || g.PacketIntervalUS > 3_600_000_000 ||
		g.PacketBytes <= 0 || g.PacketBytes > 1_000_000 ||
		g.QueuePackets <= 0 || g.BufferPackets < 0 || g.JitterUS < 0 ||
		(g.DurationUS+g.PacketIntervalUS-1)/g.PacketIntervalUS > 100_000 {
		return errors.New("invalid synthetic roam-game scenario")
	}
	if g.Event == "roam" && (g.ActiveLinks != 1 || g.SurvivingLinks != 0) {
		return errors.New("roam event requires one old association and no surviving link")
	}
	if g.Event == "link_loss" && (g.ActiveLinks < 1 || g.ActiveLinks > g.Client.Radios ||
		g.SurvivingLinks < 0 || g.SurvivingLinks >= g.ActiveLinks ||
		(g.ActiveLinks > 1 && (!g.Client.MLO || g.Client.WiFiGeneration < 7))) {
		return errors.New("link-loss MLO capability mismatch")
	}
	if g.Client.MLO && g.Client.WiFiGeneration < 7 {
		return errors.New("MLO requires Wi-Fi 7 in this model")
	}
	for _, p := range []RoamPath{g.Before, g.After} {
		if len(p.CapacityMbps) == 0 || len(p.CapacityMbps) != len(p.DelayUS) || len(p.CapacityMbps) > 4 {
			return errors.New("invalid synthetic path shape")
		}
		for i := range p.CapacityMbps {
			if p.CapacityMbps[i] <= 0 || p.CapacityMbps[i] > 1_000_000 ||
				p.DelayUS[i] <= 0 || p.DelayUS[i] > 1_000_000_000 || g.JitterUS > p.DelayUS[i] {
				return errors.New("invalid synthetic hop")
			}
		}
	}
	return nil
}

// RunRoamGame simulates packets through two independent finite-queue paths.
// Roam pauses use the supplied RecoveryUS. A link-loss event with a surviving
// MLO link has zero handoff pause; its after-path capacity remains an explicit
// input. The client buffers up to BufferPackets during a pause. The observed
// gap is the time from the final pre-event packet arrival to the first
// post-event arrival, including the nominal packet interval and path delay.
func RunRoamGame(g RoamGame) (RoamGameResult, error) {
	if err := validateRoamGame(g); err != nil {
		return RoamGameResult{}, err
	}
	pause := g.RecoveryUS
	if g.Event == "link_loss" && g.SurvivingLinks > 0 {
		pause = 0
	}
	count := int((g.DurationUS + g.PacketIntervalUS - 1) / g.PacketIntervalUS)
	r := RoamGameResult{Synthetic: true,
		Model:    "virtual-time finite FIFO per hop; explicit event times and capacities; no RF, association, or QSDK behavior",
		Scenario: g, EffectivePauseUS: pause, Packets: make([]ClientPathPacket, count)}
	seed := uint64(g.Seed)
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	rng := clientPathRNG{state: seed}
	beforePending := make([]roamArrival, 0, count)
	afterPending := make([]roamArrival, 0, count)
	buffered := 0
	resume := g.EventAtUS + pause
	for i := range r.Packets {
		pkt := &r.Packets[i]
		emitted := int64(i) * g.PacketIntervalUS
		pkt.Sequence, pkt.EmittedUS = i+1, emitted
		at := emitted
		switch {
		case emitted < g.EventAtUS:
			pkt.Phase = "before"
			pkt.Hops = len(g.Before.CapacityMbps)
			beforePending = append(beforePending, roamArrival{i, at})
			continue
		case emitted < resume:
			pkt.Phase = "handoff"
			if buffered >= g.BufferPackets {
				pkt.DropReason = "roam_buffer_full"
				continue
			}
			buffered++
			at = resume
		default:
			pkt.Phase = "after"
		}
		pkt.Hops = len(g.After.CapacityMbps)
		afterPending = append(afterPending, roamArrival{i, at})
	}
	forward := func(path RoamPath, pending []roamArrival) {
		for hop, cap := range path.CapacityMbps {
			sort.Slice(pending, func(i, j int) bool {
				if pending[i].at == pending[j].at {
					return pending[i].index < pending[j].index
				}
				return pending[i].at < pending[j].at
			})
			queue := clientPathHop{}
			next := make([]roamArrival, 0, len(pending))
			service := (g.PacketBytes*8 + cap - 1) / cap
			if service < 1 {
				service = 1
			}
			for _, event := range pending {
				arrival, ok := queue.send(event.at, service, path.DelayUS[hop], g.QueuePackets, &rng, g.JitterUS)
				if !ok {
					r.Packets[event.index].DropReason = "hop_queue_full"
					continue
				}
				next = append(next, roamArrival{event.index, arrival})
			}
			pending = next
		}
		for _, event := range pending {
			pkt := &r.Packets[event.index]
			pkt.ArrivalUS = event.at
			pkt.LatencyUS = event.at - pkt.EmittedUS
		}
	}
	forward(g.Before, beforePending)
	forward(g.After, afterPending)
	// Once the old association has stopped, packets still queued on that
	// synthetic path cannot be credited as forwarded during recovery.
	if pause > 0 {
		for i := range r.Packets {
			pkt := &r.Packets[i]
			if pkt.Phase == "before" && pkt.DropReason == "" && pkt.ArrivalUS > g.EventAtUS {
				pkt.DropReason = "old_path_cutover"
				pkt.ArrivalUS, pkt.LatencyUS = 0, 0
			}
		}
	}
	r.Before = summarizeClientPath(r.Packets, "before")
	r.Handoff = summarizeClientPath(r.Packets, "handoff")
	r.After = summarizeClientPath(r.Packets, "after")
	r.Total = summarizeClientPath(r.Packets, "")
	var preLast, postFirst int64
	var havePre, havePost bool
	for _, p := range r.Packets {
		if p.DropReason != "" {
			continue
		}
		if p.Phase == "before" && (!havePre || p.ArrivalUS > preLast) {
			preLast, havePre = p.ArrivalUS, true
		}
		if p.Phase != "before" && (!havePost || p.ArrivalUS < postFirst) {
			postFirst, havePost = p.ArrivalUS, true
		}
	}
	if havePre && havePost && postFirst > preLast {
		r.ObservedTrafficGapUS = postFirst - preLast
		if r.ObservedTrafficGapUS > g.PacketIntervalUS {
			r.ExcessTrafficGapUS = r.ObservedTrafficGapUS - g.PacketIntervalUS
		}
	}
	return r, nil
}

// SortRoamGameResults gives stable output independent of input case order.
func SortRoamGameResults(results []RoamGameResult) {
	sort.Slice(results, func(i, j int) bool { return results[i].Scenario.Name < results[j].Scenario.Name })
}
