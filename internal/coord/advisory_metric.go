package coord

import (
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// AdvisoryLinkEvidence contains observations that can rank paths but do not
// establish client throughput or forwarding latency. A scan-cache candidate
// has no measured TX rate; its capacity remains unknown even when its signal
// and advertised channel width are available.
type AdvisoryLinkEvidence struct {
	SignalDBm   int8
	NoiseDBm    int8
	WidthMHz    uint16
	TXRate100K  uint16
	RetryPermil uint8
}

type AdvisoryPathEdge struct {
	PathEdge
	Evidence AdvisoryLinkEvidence
}

// CurrentLinkEvidence uses the associated link's actual TX-rate observation.
// A zero TXRate stays unknown; it is never filled from the radio's nominal
// width or standard generation.
func CurrentLinkEvidence(link wmproto.LinkRecord, radio wmproto.RadioRecord) AdvisoryLinkEvidence {
	return AdvisoryLinkEvidence{SignalDBm: link.RSSI, NoiseDBm: link.NoiseDBm,
		WidthMHz: radio.Width, TXRate100K: link.TXRate, RetryPermil: link.RetryPermil}
}

// CandidateLinkEvidence preserves the absence of measured capacity. The
// narrower of the observed child and parent operating widths is used only as
// an ordinal capability cue, never as negotiated PHY rate.
func CandidateLinkEvidence(candidate pathtelemetry.Candidate,
	child, parent wmproto.RadioRecord) AdvisoryLinkEvidence {
	width := child.Width
	if parent.Width < width {
		width = parent.Width
	}
	return AdvisoryLinkEvidence{SignalDBm: candidate.SignalDBm, WidthMHz: width}
}

// AdvisoryPathCost returns a bounded integer path weight. The 1000-unit base
// makes a hop expensive; signal, width, retry and low observed PHY rate only
// refine the order. These weights are intentionally ordinal, not a prediction
// of Mbps or milliseconds. Unknown signal/rate incurs a penalty instead of
// being treated as a perfect link.
func AdvisoryPathCost(e AdvisoryLinkEvidence) uint32 {
	cost := uint32(1000)
	switch {
	case e.WidthMHz >= 320:
	case e.WidthMHz >= 160:
		cost += 80
	case e.WidthMHz >= 80:
		cost += 160
	case e.WidthMHz >= 40:
		cost += 240
	case e.WidthMHz >= 20:
		cost += 320
	default:
		cost += 400
	}
	if e.SignalDBm >= 0 || e.SignalDBm < -120 {
		cost += 450
	} else if e.SignalDBm < -55 {
		penalty := uint32(-55-int(e.SignalDBm)) * 18
		if penalty > 720 {
			penalty = 720
		}
		cost += penalty
	}
	if e.NoiseDBm < 0 && e.NoiseDBm >= -120 && e.SignalDBm > e.NoiseDBm {
		snr := int(e.SignalDBm) - int(e.NoiseDBm)
		if snr < 25 {
			cost += uint32(25-snr) * 12
		}
	}
	if e.TXRate100K == 0 {
		cost += 200
	} else {
		cost += uint32(e.RetryPermil) * 2
		if e.TXRate100K < 1000 {
			cost += 150
		} else if e.TXRate100K < 2000 {
			cost += 75
		}
	}
	return cost
}

// PlanAdvisoryParents applies one common cost scale to all fresh edges. It is
// intentionally separate from the opt-in hardware actor: scan-cache signal
// and channel width cannot establish target capacity or justify a switch.
func PlanAdvisoryParents(root wmproto.NodeID, now time.Time, edges []AdvisoryPathEdge,
	current map[wmproto.NodeID]ParentState, maxAge, holdDown time.Duration) []ParentChoice {
	weighted := make([]PathEdge, 0, len(edges))
	for _, edge := range edges {
		p := edge.PathEdge
		p.Cost = AdvisoryPathCost(edge.Evidence)
		weighted = append(weighted, p)
	}
	return PlanParents(root, now, weighted, current, ParentPolicy{
		MaxAge: maxAge, MinGain: 250, HoldDown: holdDown,
	})
}

// AdvisoryUpgradeMeasured requires fresh, verified rate evidence for both
// edges. A normal unassociated candidate has TXRate100K=0 and fails. This
// helper alone does not authorize an association or prove forwarding.
func AdvisoryUpgradeMeasured(current, target AdvisoryPathEdge, now time.Time, maxAge time.Duration) bool {
	if now.IsZero() || maxAge <= 0 {
		return false
	}
	for _, edge := range []AdvisoryPathEdge{current, target} {
		if !edge.Verified || edge.SeenAt.IsZero() || edge.SeenAt.After(now) ||
			now.Sub(edge.SeenAt) > maxAge || edge.Evidence.TXRate100K == 0 {
			return false
		}
	}
	return true
}
