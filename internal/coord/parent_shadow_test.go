package coord

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

func shadowNode(b byte) wmproto.NodeID { return wmproto.NodeID{b} }

func shadowTrial() ShadowParentInput {
	now := time.Unix(1_800_000_000, 0)
	root, a, b := shadowNode(1), shadowNode(2), shadowNode(3)
	edge := func(child, parent wmproto.NodeID, window string) ShadowParentEdge {
		return ShadowParentEdge{Child: child, Parent: parent, WindowID: window,
			ObservedAt: now.Add(-time.Minute), APIdentityVerified: true,
			BidirectionalForwarding: true, L2Isolated: true}
	}
	path := func(node wmproto.NodeID, window string, low, high, p95low, p95high, lossLow, lossHigh uint32) ShadowPathMetric {
		return ShadowPathMetric{Node: node, WindowID: window, ObservedAt: now.Add(-time.Minute),
			OfferedKbps: 600_000, Samples: 1_000, ConfidencePermille: 990, GoodputLowKbps: low,
			GoodputHighKbps: high, P95LowUS: p95low, P95HighUS: p95high,
			LossLowPPM: lossLow, LossHighPPM: lossHigh}
	}
	return ShadowParentInput{
		Root: root, Now: now,
		Current: ShadowParentTree{CohortID: "matched-load-1", WindowID: "star-block-1",
			Edges: []ShadowParentEdge{edge(a, root, "star-block-1"), edge(b, root, "star-block-1")},
			Paths: []ShadowPathMetric{path(a, "star-block-1", 500_000, 510_000, 4_000, 4_500, 100, 200),
				path(b, "star-block-1", 400_000, 410_000, 6_000, 6_500, 200, 300)}},
		Challenger: ShadowParentTree{CohortID: "matched-load-1", WindowID: "chain-block-1",
			Edges: []ShadowParentEdge{edge(a, root, "chain-block-1"), edge(b, a, "chain-block-1")},
			Paths: []ShadowPathMetric{path(a, "chain-block-1", 500_000, 510_000, 4_000, 4_500, 100, 200),
				path(b, "chain-block-1", 450_000, 460_000, 5_000, 5_500, 100, 200)}},
		Recovery: []ShadowRecovery{{Node: b, VerifiedAt: now.Add(-time.Minute),
			IndependentManagement: true, RollbackArmed: true, RollbackTested: true}},
		Policy: ShadowParentPolicy{MaxAge: 5 * time.Minute, MinSamples: 1_000, MinConfidencePermille: 990,
			MinGoodputGainKbps: 20_000, MinP95GainUS: 500,
			MaxGoodputRegressionKbps: 10_000, MaxP95RegressionUS: 500,
			MaxLossRegressionPPM: 100},
	}
}

func TestEvaluateShadowParentAbstainsWithoutProof(t *testing.T) {
	tests := []struct {
		name   string
		change func(*ShadowParentInput)
		want   string
	}{
		{"current T2 has no measured alternate", func(in *ShadowParentInput) {
			in.Challenger.Paths = nil
		}, "challenger_measurement_incomplete"},
		{"candidate link has no bidirectional forwarding", func(in *ShadowParentInput) {
			in.Challenger.Edges[1].BidirectionalForwarding = false
		}, "invalid_challenger_tree"},
		{"candidate edge observation is stale", func(in *ShadowParentInput) {
			in.Challenger.Edges[1].ObservedAt = in.Now.Add(-time.Hour)
		}, "invalid_challenger_tree"},
		{"same window reused for both trees", func(in *ShadowParentInput) {
			in.Challenger.WindowID = in.Current.WindowID
		}, "invalid_measurement_window"},
		{"candidate edge from another window", func(in *ShadowParentInput) {
			in.Challenger.Edges[1].WindowID = in.Current.WindowID
		}, "invalid_challenger_tree"},
		{"candidate path from another window", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].WindowID = in.Current.WindowID
		}, "challenger_measurement_incomplete"},
		{"candidate link enters a bridge", func(in *ShadowParentInput) {
			in.Challenger.Edges[1].L2Isolated = false
		}, "invalid_challenger_tree"},
		{"parent cycle", func(in *ShadowParentInput) {
			in.Challenger.Edges[0].Parent = shadowNode(3)
		}, "invalid_challenger_tree"},
		{"unknown parent", func(in *ShadowParentInput) {
			in.Challenger.Edges[1].Parent = shadowNode(4)
		}, "invalid_challenger_tree"},
		{"no independent rescue", func(in *ShadowParentInput) {
			in.Recovery[0].IndependentManagement = false
		}, "rollback_unverified"},
		{"rollback untested", func(in *ShadowParentInput) {
			in.Recovery[0].RollbackTested = false
		}, "rollback_unverified"},
		{"stale recovery", func(in *ShadowParentInput) {
			in.Recovery[0].VerifiedAt = in.Now.Add(-time.Hour)
		}, "rollback_unverified"},
		{"unmatched load cohort", func(in *ShadowParentInput) {
			in.Challenger.CohortID = "different-load"
		}, "unmatched_load"},
		{"unmatched offered load", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].OfferedKbps++
		}, "unmatched_load"},
		{"stale candidate sample", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].ObservedAt = in.Now.Add(-time.Hour)
		}, "challenger_measurement_incomplete"},
		{"too few loaded samples", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].Samples = 30
		}, "challenger_measurement_incomplete"},
		{"unqualified uncertainty", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].ConfidencePermille = 900
		}, "challenger_measurement_incomplete"},
		{"uncertain gain", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].GoodputLowKbps = 405_000
			in.Challenger.Paths[1].GoodputHighKbps = 415_000
			in.Challenger.Paths[1].P95LowUS = 5_900
			in.Challenger.Paths[1].P95HighUS = 6_400
		}, "gain_not_proven"},
		{"gain only on unchanged path", func(in *ShadowParentInput) {
			in.Challenger.Paths[0].GoodputLowKbps = 550_000
			in.Challenger.Paths[0].GoodputHighKbps = 560_000
			in.Challenger.Paths[1].GoodputLowKbps = 400_000
			in.Challenger.Paths[1].GoodputHighKbps = 410_000
			in.Challenger.Paths[1].P95LowUS = 6_000
			in.Challenger.Paths[1].P95HighUS = 6_500
			in.Challenger.Paths[1].LossLowPPM = 200
			in.Challenger.Paths[1].LossHighPPM = 300
		}, "gain_not_proven"},
		{"loss regression", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].LossHighPPM = 500
		}, "regression_not_excluded"},
		{"duplicate node measurement", func(in *ShadowParentInput) {
			in.Challenger.Paths[1].Node = shadowNode(2)
		}, "challenger_measurement_incomplete"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := shadowTrial()
			tc.change(&in)
			got := EvaluateShadowParent(in)
			if got.PreferChallenger || got.Reason != tc.want || len(got.Changed) != 0 {
				t.Fatalf("decision=%+v; want abstain %q", got, tc.want)
			}
		})
	}
}

func TestEvaluateShadowParentPrefersOnlyMeasuredGuardedGain(t *testing.T) {
	in := shadowTrial()
	got := EvaluateShadowParent(in)
	if !got.PreferChallenger || got.Reason != "measured_gain_with_guarded_recovery" ||
		len(got.Changed) != 1 || got.Changed[0] != shadowNode(3) {
		t.Fatalf("guarded measured gain: %+v", got)
	}
	// Reordering reports cannot change the decision or the changed node list.
	in.Current.Edges[0], in.Current.Edges[1] = in.Current.Edges[1], in.Current.Edges[0]
	in.Challenger.Paths[0], in.Challenger.Paths[1] = in.Challenger.Paths[1], in.Challenger.Paths[0]
	got = EvaluateShadowParent(in)
	if !got.PreferChallenger || len(got.Changed) != 1 || got.Changed[0] != shadowNode(3) {
		t.Fatalf("order-dependent decision: %+v", got)
	}
}
