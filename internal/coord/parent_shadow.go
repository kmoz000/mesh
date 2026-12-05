package coord

import (
	"sort"
	"time"

	"wantasticmesh/internal/wmproto"
)

// ShadowParentEdge is a measured, isolated AP-to-STA forwarding edge. These
// booleans are evidence supplied by a separate hardware collector; this pure
// evaluator neither discovers nor changes a radio or route. WindowID must
// identify the same measured topology window as the path metrics.
type ShadowParentEdge struct {
	Child, Parent           wmproto.NodeID
	WindowID                string
	ObservedAt              time.Time
	APIdentityVerified      bool
	BidirectionalForwarding bool
	L2Isolated              bool
}

// ShadowPathMetric is a loaded, end-to-end receiver measurement to one relay.
// Bounds must be confidence intervals from matched A/B blocks, not PHY rates
// or a small idle ping sample. WindowID binds them to the edge observations;
// the collector must independently prove the edge bracketed the loaded path.
// Loss is packets per million offered packets.
type ShadowPathMetric struct {
	Node               wmproto.NodeID
	WindowID           string
	ObservedAt         time.Time
	OfferedKbps        uint32
	Samples            uint32
	ConfidencePermille uint16
	GoodputLowKbps     uint32
	GoodputHighKbps    uint32
	P95LowUS           uint32
	P95HighUS          uint32
	LossLowPPM         uint32
	LossHighPPM        uint32
}

// ShadowParentTree contains one parent per relay and a matched end-to-end
// measurement for every relay. CohortID identifies the predeclared load and
// time-block pairing used for both candidate trees. WindowID distinguishes
// the actual measurement window for one tree from the other tree's window.
type ShadowParentTree struct {
	CohortID string
	WindowID string
	Edges    []ShadowParentEdge
	Paths    []ShadowPathMetric
}

// ShadowRecovery must be fresh for every relay whose parent would change.
// An independent management path and an armed, tested rollback are both
// required before even an advisory preference can be returned.
type ShadowRecovery struct {
	Node                  wmproto.NodeID
	VerifiedAt            time.Time
	IndependentManagement bool
	RollbackArmed         bool
	RollbackTested        bool
}

type ShadowParentPolicy struct {
	MaxAge                   time.Duration
	MinSamples               uint32
	MinConfidencePermille    uint16
	MinGoodputGainKbps       uint32
	MinP95GainUS             uint32
	MaxGoodputRegressionKbps uint32
	MaxP95RegressionUS       uint32
	MaxLossRegressionPPM     uint32
}

type ShadowParentInput struct {
	Root       wmproto.NodeID
	Now        time.Time
	Current    ShadowParentTree
	Challenger ShadowParentTree
	Recovery   []ShadowRecovery
	Policy     ShadowParentPolicy
}

// ShadowParentDecision is advisory only. PreferChallenger never actuates a
// parent, power, channel, bridge, or route change.
type ShadowParentDecision struct {
	PreferChallenger bool
	Reason           string
	Changed          []wmproto.NodeID
}

// EvaluateShadowParent requires rooted acyclic trees, complete fresh loaded
// measurements, bounded uncertainty, no material regression anywhere, and a
// confidence-separated gain somewhere. Unknown evidence always abstains.
func EvaluateShadowParent(in ShadowParentInput) ShadowParentDecision {
	abstain := func(reason string) ShadowParentDecision { return ShadowParentDecision{Reason: reason} }
	if in.Root == (wmproto.NodeID{}) || in.Now.IsZero() || in.Policy.MaxAge <= 0 ||
		in.Policy.MinSamples < 100 || in.Policy.MinConfidencePermille < 950 ||
		in.Policy.MinConfidencePermille > 1_000 ||
		(in.Policy.MinGoodputGainKbps == 0 && in.Policy.MinP95GainUS == 0) {
		return abstain("invalid_policy")
	}
	if in.Current.WindowID == "" || in.Challenger.WindowID == "" ||
		in.Current.WindowID == in.Challenger.WindowID {
		return abstain("invalid_measurement_window")
	}
	current, ok := shadowParents(in.Root, in.Current.Edges, in.Current.WindowID, in.Now, in.Policy.MaxAge)
	if !ok {
		return abstain("invalid_current_tree")
	}
	challenger, ok := shadowParents(in.Root, in.Challenger.Edges, in.Challenger.WindowID, in.Now, in.Policy.MaxAge)
	if !ok || len(challenger) != len(current) {
		return abstain("invalid_challenger_tree")
	}
	var changed []wmproto.NodeID
	for node, parent := range current {
		other, exists := challenger[node]
		if !exists {
			return abstain("different_node_set")
		}
		if other != parent {
			changed = append(changed, node)
		}
	}
	if len(changed) == 0 {
		return abstain("no_parent_change")
	}
	sort.Slice(changed, func(i, j int) bool { return less(changed[i], changed[j]) })
	for _, node := range changed {
		valid := false
		for _, recovery := range in.Recovery {
			if recovery.Node == node && recovery.IndependentManagement && recovery.RollbackArmed &&
				recovery.RollbackTested && shadowFresh(in.Now, recovery.VerifiedAt, in.Policy.MaxAge) {
				valid = true
				break
			}
		}
		if !valid {
			return abstain("rollback_unverified")
		}
	}
	if in.Current.CohortID == "" || in.Current.CohortID != in.Challenger.CohortID {
		return abstain("unmatched_load")
	}
	base, ok := shadowMetrics(in.Current.Paths, current, in.Current.WindowID, in.Now, in.Policy)
	if !ok {
		return abstain("current_measurement_incomplete")
	}
	trial, ok := shadowMetrics(in.Challenger.Paths, challenger, in.Challenger.WindowID, in.Now, in.Policy)
	if !ok {
		return abstain("challenger_measurement_incomplete")
	}
	changedSet := make(map[wmproto.NodeID]bool, len(changed))
	for _, node := range changed {
		changedSet[node] = true
	}
	usefulGain := false
	for node, b := range base {
		c := trial[node]
		if b.OfferedKbps != c.OfferedKbps {
			return abstain("unmatched_load")
		}
		if uint64(c.GoodputLowKbps)+uint64(in.Policy.MaxGoodputRegressionKbps) < uint64(b.GoodputHighKbps) ||
			uint64(c.P95HighUS) > uint64(b.P95LowUS)+uint64(in.Policy.MaxP95RegressionUS) ||
			uint64(c.LossHighPPM) > uint64(b.LossLowPPM)+uint64(in.Policy.MaxLossRegressionPPM) {
			return abstain("regression_not_excluded")
		}
		if changedSet[node] && in.Policy.MinGoodputGainKbps > 0 && uint64(c.GoodputLowKbps) >= uint64(b.GoodputHighKbps)+uint64(in.Policy.MinGoodputGainKbps) {
			usefulGain = true
		}
		if changedSet[node] && in.Policy.MinP95GainUS > 0 && uint64(c.P95HighUS)+uint64(in.Policy.MinP95GainUS) <= uint64(b.P95LowUS) {
			usefulGain = true
		}
	}
	if !usefulGain {
		return abstain("gain_not_proven")
	}
	return ShadowParentDecision{PreferChallenger: true, Reason: "measured_gain_with_guarded_recovery", Changed: changed}
}

func shadowParents(root wmproto.NodeID, edges []ShadowParentEdge, windowID string, now time.Time, maxAge time.Duration) (map[wmproto.NodeID]wmproto.NodeID, bool) {
	if len(edges) == 0 {
		return nil, false
	}
	parents := make(map[wmproto.NodeID]wmproto.NodeID, len(edges))
	for _, edge := range edges {
		if edge.Child == (wmproto.NodeID{}) || edge.Parent == (wmproto.NodeID{}) ||
			edge.Child == root || edge.Child == edge.Parent || edge.WindowID != windowID ||
			!shadowFresh(now, edge.ObservedAt, maxAge) || !edge.APIdentityVerified ||
			!edge.BidirectionalForwarding || !edge.L2Isolated {
			return nil, false
		}
		if _, duplicate := parents[edge.Child]; duplicate {
			return nil, false
		}
		parents[edge.Child] = edge.Parent
	}
	for node := range parents {
		seen := make(map[wmproto.NodeID]bool, len(edges))
		for node != root {
			if seen[node] {
				return nil, false
			}
			seen[node] = true
			parent, exists := parents[node]
			if !exists {
				return nil, false
			}
			node = parent
		}
	}
	return parents, true
}

func shadowFresh(now, observed time.Time, maxAge time.Duration) bool {
	return !observed.IsZero() && !observed.After(now) && now.Sub(observed) <= maxAge
}

func shadowMetrics(paths []ShadowPathMetric, parents map[wmproto.NodeID]wmproto.NodeID, windowID string, now time.Time, policy ShadowParentPolicy) (map[wmproto.NodeID]ShadowPathMetric, bool) {
	if len(paths) != len(parents) {
		return nil, false
	}
	metrics := make(map[wmproto.NodeID]ShadowPathMetric, len(paths))
	for _, path := range paths {
		if _, exists := parents[path.Node]; !exists || path.WindowID != windowID ||
			!shadowFresh(now, path.ObservedAt, policy.MaxAge) ||
			path.Samples < policy.MinSamples || path.ConfidencePermille < policy.MinConfidencePermille ||
			path.ConfidencePermille > 1_000 || path.OfferedKbps == 0 ||
			path.GoodputLowKbps > path.GoodputHighKbps || path.GoodputHighKbps > path.OfferedKbps ||
			path.P95LowUS == 0 || path.P95LowUS > path.P95HighUS ||
			path.LossLowPPM > path.LossHighPPM || path.LossHighPPM > 1_000_000 {
			return nil, false
		}
		if _, duplicate := metrics[path.Node]; duplicate {
			return nil, false
		}
		metrics[path.Node] = path
	}
	return metrics, true
}
