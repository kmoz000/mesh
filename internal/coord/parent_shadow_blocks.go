package coord

import (
	"sort"
	"time"

	"wantasticmesh/internal/wmproto"
)

// ShadowWorstBlockPath is one receiver-confirmed whole-path observation in a
// predeclared matched load block. It is not a per-hop PHY-rate estimate.
type ShadowWorstBlockPath struct {
	Node        wmproto.NodeID
	NodeBootID  string
	ObservedAt  time.Time // root-clock capture receipt; never relay uptime
	OfferedKbps uint32
	GoodputKbps uint32
	P95US       uint32
	LossPPM     uint32
}

// ShadowWorstBlockArm binds one topology arm to an immutable raw capture.
// EvidenceDigest must hash the raw capture without its assigned window ID;
// the collector, not this pure evaluator, must verify that provenance.
type ShadowWorstBlockArm struct {
	ParentWindowID string
	WindowID       string
	EvidenceDigest [32]byte
	RootBootID     string
	RootClockID    string
	StartAt        time.Time // root-clock window, same domain as ObservedAt
	EndAt          time.Time
	Paths          []ShadowWorstBlockPath
}

// ShadowWorstBlockPair compares two topology windows under one matched load.
// PairID must be unique within an evaluation. Each side has every relay once.
type ShadowWorstBlockPair struct {
	PairID     string
	Current    ShadowWorstBlockArm
	Challenger ShadowWorstBlockArm
}

type ShadowWorstPolicy struct {
	RequiredBlocks      uint8
	MinWorstGainUS      uint32
	MinGoodputKbps      uint32
	MaxLossPPM          uint32
	RootBootID          string
	RootClockID         string // one root monotonic clock domain for all arm receipts
	ExperimentStart     time.Time
	ExperimentEnd       time.Time
	MaxExperimentLength time.Duration
	MaxResultAge        time.Duration
	MaxPairGap          time.Duration
}

type ShadowWorstBlockGain struct {
	PairID            string
	CurrentWorstUS    uint32
	ChallengerWorstUS uint32
	GainUS            int64
}

// ShadowWorstDecision is descriptive and advisory. It has no calibrated
// confidence level, and even a preference cannot authorize live actuation.
type ShadowWorstDecision struct {
	PreferChallenger bool
	Reason           string
	Changed          []wmproto.NodeID
	Blocks           []ShadowWorstBlockGain
}

// EvaluateShadowWorstPath first applies the rooted-tree, isolation, recovery,
// and interval-bound gates from EvaluateShadowParent. It then requires a
// predeclared number of complete paired blocks in which the worst relay's
// loaded p95 improves by at least MinWorstGainUS every time. Distinct capture
// digests, nonoverlapping root-clock windows, and adjacent arms within the
// declared pair gap reject simple block replay. Either arm may come first.
// This prevents a gain on a non-bottleneck relay from being called a
// whole-network gain. The collector must still authenticate raw provenance.
func EvaluateShadowWorstPath(in ShadowParentInput, pairs []ShadowWorstBlockPair, policy ShadowWorstPolicy) ShadowWorstDecision {
	abstain := func(reason string) ShadowWorstDecision { return ShadowWorstDecision{Reason: reason} }
	base := EvaluateShadowParent(in)
	if !base.PreferChallenger {
		return abstain(base.Reason)
	}
	if policy.RequiredBlocks < 8 || len(pairs) != int(policy.RequiredBlocks) ||
		policy.MinWorstGainUS == 0 || policy.MinGoodputKbps == 0 ||
		policy.MaxLossPPM > 1_000_000 || policy.RootBootID == "" || policy.RootClockID == "" ||
		policy.ExperimentStart.IsZero() || !policy.ExperimentEnd.After(policy.ExperimentStart) ||
		policy.MaxExperimentLength <= 0 || policy.ExperimentEnd.Sub(policy.ExperimentStart) > policy.MaxExperimentLength ||
		policy.MaxResultAge <= 0 || policy.MaxPairGap <= 0 ||
		policy.MaxPairGap > policy.MaxExperimentLength ||
		policy.ExperimentEnd.After(in.Now) ||
		in.Now.Sub(policy.ExperimentEnd) > policy.MaxResultAge {
		return abstain("invalid_worst_path_policy")
	}
	nodes := make(map[wmproto.NodeID]bool, len(in.Current.Edges))
	for _, edge := range in.Current.Edges {
		nodes[edge.Child] = true
	}
	seen := make(map[string]bool, len(pairs))
	seenWindows := make(map[string]bool, 2*len(pairs))
	seenCaptures := make(map[[32]byte]bool, 2*len(pairs))
	nodeBoots := make(map[wmproto.NodeID]string, len(nodes))
	type span struct {
		start, end time.Time
		pairID     string
	}
	spans := make([]span, 0, 2*len(pairs))
	gains := make([]ShadowWorstBlockGain, 0, len(pairs))
	allImprove := true
	for _, pair := range pairs {
		if pair.PairID == "" || seen[pair.PairID] {
			return abstain("matched_blocks_incomplete")
		}
		seen[pair.PairID] = true
		current, ok := shadowWorstBlockPaths(pair.Current, nodes, in.Current.WindowID, policy, nodeBoots)
		if !ok {
			return abstain("matched_blocks_incomplete")
		}
		challenger, ok := shadowWorstBlockPaths(pair.Challenger, nodes, in.Challenger.WindowID, policy, nodeBoots)
		if !ok {
			return abstain("matched_blocks_incomplete")
		}
		for _, arm := range []ShadowWorstBlockArm{pair.Current, pair.Challenger} {
			if seenWindows[arm.WindowID] || seenCaptures[arm.EvidenceDigest] {
				return abstain("replayed_block_capture")
			}
			seenWindows[arm.WindowID], seenCaptures[arm.EvidenceDigest] = true, true
			spans = append(spans, span{arm.StartAt, arm.EndAt, pair.PairID})
		}
		var currentWorst, challengerWorst uint32
		for node, before := range current {
			after := challenger[node]
			if before.OfferedKbps != after.OfferedKbps {
				return abstain("unmatched_load")
			}
			if uint64(after.GoodputKbps)+uint64(in.Policy.MaxGoodputRegressionKbps) < uint64(before.GoodputKbps) ||
				uint64(after.P95US) > uint64(before.P95US)+uint64(in.Policy.MaxP95RegressionUS) ||
				uint64(after.LossPPM) > uint64(before.LossPPM)+uint64(in.Policy.MaxLossRegressionPPM) {
				return abstain("block_regression")
			}
			if before.P95US > currentWorst {
				currentWorst = before.P95US
			}
			if after.P95US > challengerWorst {
				challengerWorst = after.P95US
			}
		}
		gain := int64(currentWorst) - int64(challengerWorst)
		gains = append(gains, ShadowWorstBlockGain{PairID: pair.PairID,
			CurrentWorstUS: currentWorst, ChallengerWorstUS: challengerWorst, GainUS: gain})
		if gain < int64(policy.MinWorstGainUS) {
			allImprove = false
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start.Before(spans[j].start) })
	for i := 1; i < len(spans); i++ {
		if spans[i].start.Before(spans[i-1].end) {
			return abstain("overlapping_block_capture")
		}
	}
	for i := 0; i < len(spans); i += 2 {
		if spans[i].pairID != spans[i+1].pairID {
			return abstain("unmatched_pair_order")
		}
		if spans[i+1].start.Sub(spans[i].end) > policy.MaxPairGap {
			return abstain("unmatched_pair_gap")
		}
	}
	if !spans[len(spans)-1].end.Equal(policy.ExperimentEnd) {
		return abstain("experiment_horizon_mismatch")
	}
	if !allImprove {
		return ShadowWorstDecision{Reason: "worst_path_gain_not_consistent", Blocks: gains}
	}
	return ShadowWorstDecision{PreferChallenger: true, Reason: "observed_worst_path_gain_in_all_blocks",
		Changed: base.Changed, Blocks: gains}
}

func shadowWorstBlockPaths(arm ShadowWorstBlockArm, nodes map[wmproto.NodeID]bool,
	parentWindowID string, policy ShadowWorstPolicy, nodeBoots map[wmproto.NodeID]string) (map[wmproto.NodeID]ShadowWorstBlockPath, bool) {
	if arm.ParentWindowID != parentWindowID || arm.WindowID == "" || arm.EvidenceDigest == ([32]byte{}) ||
		arm.RootBootID != policy.RootBootID || arm.RootClockID != policy.RootClockID ||
		arm.StartAt.Before(policy.ExperimentStart) ||
		arm.EndAt.After(policy.ExperimentEnd) || !arm.EndAt.After(arm.StartAt) ||
		len(arm.Paths) != len(nodes) {
		return nil, false
	}
	out := make(map[wmproto.NodeID]ShadowWorstBlockPath, len(arm.Paths))
	for _, path := range arm.Paths {
		if !nodes[path.Node] || path.NodeBootID == "" || path.ObservedAt.Before(arm.StartAt) ||
			path.ObservedAt.After(arm.EndAt) ||
			path.OfferedKbps == 0 || path.GoodputKbps < policy.MinGoodputKbps ||
			path.GoodputKbps > path.OfferedKbps || path.P95US == 0 ||
			path.LossPPM > policy.MaxLossPPM || path.LossPPM > 1_000_000 {
			return nil, false
		}
		if _, duplicate := out[path.Node]; duplicate {
			return nil, false
		}
		if boot := nodeBoots[path.Node]; boot != "" && boot != path.NodeBootID {
			return nil, false
		}
		nodeBoots[path.Node] = path.NodeBootID
		out[path.Node] = path
	}
	return out, true
}
