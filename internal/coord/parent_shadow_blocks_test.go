package coord

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"
)

func shadowWorstFixture() (ShadowParentInput, []ShadowWorstBlockPair, ShadowWorstPolicy) {
	in := shadowTrial()
	for i := range in.Current.Edges {
		in.Current.Edges[i].ObservedAt = in.Now.Add(-5 * time.Second)
		in.Challenger.Edges[i].ObservedAt = in.Now.Add(-5 * time.Second)
		in.Current.Paths[i].ObservedAt = in.Now.Add(-5 * time.Second)
		in.Challenger.Paths[i].ObservedAt = in.Now.Add(-5 * time.Second)
	}
	in.Recovery[0].VerifiedAt = in.Now.Add(-5 * time.Second)
	for _, paths := range [][]ShadowPathMetric{in.Current.Paths, in.Challenger.Paths} {
		for i := range paths {
			paths[i].OfferedKbps = 180_000 // below the 192 Mb/s pilot ceiling
		}
	}
	in.Current.Paths[0].GoodputLowKbps, in.Current.Paths[0].GoodputHighKbps = 150_000, 155_000
	in.Challenger.Paths[0].GoodputLowKbps, in.Challenger.Paths[0].GoodputHighKbps = 150_000, 155_000
	in.Current.Paths[1].GoodputLowKbps, in.Current.Paths[1].GoodputHighKbps = 110_000, 115_000
	in.Challenger.Paths[1].GoodputLowKbps, in.Challenger.Paths[1].GoodputHighKbps = 140_000, 145_000
	policy := ShadowWorstPolicy{RequiredBlocks: 12, MinWorstGainUS: 500,
		MinGoodputKbps: 100_000, MaxLossPPM: 1_000,
		RootBootID: "root-boot-1", RootClockID: "root-CLOCK_MONOTONIC",
		ExperimentStart:     in.Now.Add(-5 * time.Minute),
		MaxExperimentLength: 30 * time.Minute, MaxResultAge: 5 * time.Minute,
		MaxPairGap: 5 * time.Second}
	policy.ExperimentEnd = policy.ExperimentStart.Add(23*12*time.Second + 10*time.Second)
	path := func(node byte, observed time.Time, goodput, p95, loss uint32) ShadowWorstBlockPath {
		return ShadowWorstBlockPath{Node: shadowNode(node), NodeBootID: fmt.Sprintf("node-%d-boot", node),
			ObservedAt: observed, OfferedKbps: 180_000,
			GoodputKbps: goodput, P95US: p95, LossPPM: loss}
	}
	arm := func(parentWindow, id string, index int, first, second ShadowWorstBlockPath) ShadowWorstBlockArm {
		start := policy.ExperimentStart.Add(time.Duration(index) * 12 * time.Second)
		end := start.Add(10 * time.Second)
		first.ObservedAt, second.ObservedAt = start.Add(5*time.Second), start.Add(5*time.Second)
		return ShadowWorstBlockArm{ParentWindowID: parentWindow, WindowID: id,
			EvidenceDigest: sha256.Sum256([]byte("raw-capture-" + id)),
			RootBootID:     policy.RootBootID, RootClockID: policy.RootClockID,
			StartAt: start, EndAt: end, Paths: []ShadowWorstBlockPath{first, second}}
	}
	pairs := make([]ShadowWorstBlockPair, 12)
	for i := range pairs {
		pairs[i] = ShadowWorstBlockPair{PairID: fmt.Sprintf("matched-%02d", i),
			Current: arm(in.Current.WindowID, fmt.Sprintf("star-%02d", i), 2*i,
				path(2, time.Time{}, 150_000, 4_000, 150),
				path(3, time.Time{}, 112_000, 6_000, 250)),
			Challenger: arm(in.Challenger.WindowID, fmt.Sprintf("chain-%02d", i), 2*i+1,
				path(2, time.Time{}, 150_000, 4_000, 150),
				path(3, time.Time{}, 142_000, 5_000, 150))}
	}
	return in, pairs, policy
}

func TestShadowWorstPathAbstainsWhenBottleneckUnchanged(t *testing.T) {
	in, pairs, policy := shadowWorstFixture()
	// The changed relay improves, but an unchanged relay remains the 30 ms
	// network bottleneck. The original advisory scorer may prefer this gain.
	in.Current.Paths[0].P95LowUS, in.Current.Paths[0].P95HighUS = 30_000, 30_000
	in.Challenger.Paths[0].P95LowUS, in.Challenger.Paths[0].P95HighUS = 30_000, 30_000
	if !EvaluateShadowParent(in).PreferChallenger {
		t.Fatal("fixture must pass the original changed-node gate")
	}
	for i := range pairs {
		pairs[i].Current.Paths[0].P95US = 30_000
		pairs[i].Challenger.Paths[0].P95US = 30_000
	}
	got := EvaluateShadowWorstPath(in, pairs, policy)
	if got.PreferChallenger || got.Reason != "worst_path_gain_not_consistent" ||
		len(got.Blocks) != 12 || got.Blocks[0].GainUS != 0 {
		t.Fatalf("unchanged bottleneck: %+v", got)
	}
}

func TestShadowWorstPathObservesConsistentGuardedGain(t *testing.T) {
	in, pairs, policy := shadowWorstFixture()
	got := EvaluateShadowWorstPath(in, pairs, policy)
	if !got.PreferChallenger || got.Reason != "observed_worst_path_gain_in_all_blocks" ||
		len(got.Changed) != 1 || got.Changed[0] != shadowNode(3) ||
		len(got.Blocks) != 12 || got.Blocks[0].GainUS != 1_000 {
		t.Fatalf("matched worst-path gain: %+v", got)
	}
}

func TestShadowWorstPathAllowsEitherMatchedArmOrder(t *testing.T) {
	in, pairs, policy := shadowWorstFixture()
	a, b := &pairs[3].Current, &pairs[3].Challenger
	a.StartAt, b.StartAt = b.StartAt, a.StartAt
	a.EndAt, b.EndAt = b.EndAt, a.EndAt
	for i := range a.Paths {
		a.Paths[i].ObservedAt = a.StartAt.Add(5 * time.Second)
		b.Paths[i].ObservedAt = b.StartAt.Add(5 * time.Second)
	}
	if got := EvaluateShadowWorstPath(in, pairs, policy); !got.PreferChallenger {
		t.Fatalf("randomized challenger-first order: %+v", got)
	}
}

func TestShadowWorstPathAbstainsOnIncompleteOrUnsafeBlocks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ShadowParentInput, *[]ShadowWorstBlockPair, *ShadowWorstPolicy)
		want   string
	}{
		{"missing block", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			*p = (*p)[:11]
		}, "invalid_worst_path_policy"},
		{"duplicate pair", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].PairID = (*p)[0].PairID
		}, "matched_blocks_incomplete"},
		{"missing relay metric", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.Paths = (*p)[1].Challenger.Paths[:1]
		}, "matched_blocks_incomplete"},
		{"wrong parent window", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.ParentWindowID = "old-window"
		}, "matched_blocks_incomplete"},
		{"metric outside arm window", func(in *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.Paths[1].ObservedAt = in.Now.Add(-time.Hour)
		}, "matched_blocks_incomplete"},
		{"reused window with new pair label", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Current.WindowID = (*p)[0].Current.WindowID
		}, "replayed_block_capture"},
		{"one captured pair relabeled twelve times", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			for i := 1; i < len(*p); i++ {
				(*p)[i].Current = (*p)[0].Current
				(*p)[i].Challenger = (*p)[0].Challenger
			}
		}, "replayed_block_capture"},
		{"reused raw capture digest with new window", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Current.EvidenceDigest = (*p)[0].Current.EvidenceDigest
		}, "replayed_block_capture"},
		{"overlapping arm time with new IDs", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Current.StartAt = (*p)[0].Current.StartAt
			(*p)[1].Current.EndAt = (*p)[0].Current.EndAt
			for i := range (*p)[1].Current.Paths {
				(*p)[1].Current.Paths[i].ObservedAt = (*p)[1].Current.StartAt.Add(5 * time.Second)
			}
		}, "overlapping_block_capture"},
		{"pair arms separated by another pair", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			a, b := &(*p)[0].Challenger, &(*p)[1].Challenger
			a.StartAt, b.StartAt = b.StartAt, a.StartAt
			a.EndAt, b.EndAt = b.EndAt, a.EndAt
			for i := range a.Paths {
				a.Paths[i].ObservedAt = a.StartAt.Add(5 * time.Second)
				b.Paths[i].ObservedAt = b.StartAt.Add(5 * time.Second)
			}
		}, "unmatched_pair_order"},
		{"pair exceeds declared gap", func(_ *ShadowParentInput, _ *[]ShadowWorstBlockPair, policy *ShadowWorstPolicy) {
			policy.MaxPairGap = time.Second
		}, "unmatched_pair_gap"},
		{"root boot changed", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.RootBootID = "other-root-boot"
		}, "matched_blocks_incomplete"},
		{"root clock changed", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.RootClockID = "other-clock"
		}, "matched_blocks_incomplete"},
		{"relay boot changed", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.Paths[1].NodeBootID = "other-relay-boot"
		}, "matched_blocks_incomplete"},
		{"result beyond experiment age", func(_ *ShadowParentInput, _ *[]ShadowWorstBlockPair, policy *ShadowWorstPolicy) {
			policy.MaxResultAge = time.Second
		}, "invalid_worst_path_policy"},
		{"completion later than last capture", func(_ *ShadowParentInput, _ *[]ShadowWorstBlockPair, policy *ShadowWorstPolicy) {
			policy.ExperimentEnd = policy.ExperimentEnd.Add(time.Second)
		}, "experiment_horizon_mismatch"},
		{"unmatched offered load", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.Paths[1].OfferedKbps++
		}, "unmatched_load"},
		{"one block no worst gain", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.Paths[1].P95US = 5_800
		}, "worst_path_gain_not_consistent"},
		{"one block loss regression", func(_ *ShadowParentInput, p *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			(*p)[1].Challenger.Paths[1].LossPPM = 351
		}, "block_regression"},
		{"rollback missing", func(in *ShadowParentInput, _ *[]ShadowWorstBlockPair, _ *ShadowWorstPolicy) {
			in.Recovery[0].RollbackArmed = false
		}, "rollback_unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, pairs, policy := shadowWorstFixture()
			tc.change(&in, &pairs, &policy)
			got := EvaluateShadowWorstPath(in, pairs, policy)
			if got.PreferChallenger || got.Reason != tc.want {
				t.Fatalf("decision=%+v; want abstain %q", got, tc.want)
			}
		})
	}
}
