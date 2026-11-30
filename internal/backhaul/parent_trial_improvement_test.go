package backhaul

import (
	"context"
	"testing"
	"time"
)

type fixedServiceSampler struct {
	old, target PathServiceSample
}

func (s fixedServiceSampler) Sample(_ context.Context, a ParentAssociation) (PathServiceSample, error) {
	if a.BSSID == oldParent.BSSID {
		return s.old, nil
	}
	if a.BSSID == newParent.BSSID {
		return s.target, nil
	}
	return PathServiceSample{}, ErrParentTrialInvalid
}

func TestMeasuredParentImprovementSimulation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		old, target PathServiceSample
		apply       bool
	}{
		{"both directions improve", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{125_000_000, 220_000_000, 2 * time.Millisecond, 0}, true},
		{"weak direction flat", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{105_000_000, 260_000_000, time.Millisecond, 0}, false},
		{"other direction regresses", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{130_000_000, 170_000_000, time.Millisecond, 0}, false},
		{"latency worsens", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{130_000_000, 230_000_000, 3 * time.Millisecond, 0}, false},
		{"missing upload", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{0, 230_000_000, time.Millisecond, 0}, false},
		{"missing download", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{130_000_000, 0, time.Millisecond, 0}, false},
		{"two faster connections at comparable throughput", PathServiceSample{100, 200, 12, 10}, PathServiceSample{96, 195, 7, 8}, true},
		{"only one faster connection", PathServiceSample{100, 200, 12, 10}, PathServiceSample{100, 200, 6, 10}, false},
		{"exactly ten percent faster", PathServiceSample{100, 200, 12, 10}, PathServiceSample{100, 200, 8, 9}, false},
		{"faster but upload regresses", PathServiceSample{100, 200, 12, 10}, PathServiceSample{89, 200, 7, 7}, false},
		{"faster but download regresses", PathServiceSample{100, 200, 12, 10}, PathServiceSample{100, 170, 7, 7}, false},
		{"gain with stalled upload connect", PathServiceSample{100, 200, 12, 10}, PathServiceSample{130, 220, 12, 14}, false},
		{"candidate lacks second timing", PathServiceSample{100, 200, 12, 10}, PathServiceSample{130, 220, 7, 0}, false},
		{"unknown target", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond, 0}, PathServiceSample{}, false},
		{"unknown baseline", PathServiceSample{}, PathServiceSample{130_000_000, 230_000_000, time.Millisecond, 0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeParentTrial()
			gain := &MeasuredParentImprovement{Sampler: fixedServiceSampler{tc.old, tc.target}}
			result := RunParentTrial(f, ParentTrialTarget{Association: newParent,
				Deadline: time.Second, Improvement: gain})
			if result.Applied != tc.apply ||
				(!tc.apply && tc.old.UploadBps != 0 && !result.Restored) ||
				(!tc.apply && tc.old.UploadBps == 0 && f.joins != 0) {
				t.Fatalf("result=%+v joins=%d", result, f.joins)
			}
		})
	}
}
