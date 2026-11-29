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
		{"both directions improve", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{125_000_000, 220_000_000, 2 * time.Millisecond}, true},
		{"weak direction flat", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{105_000_000, 260_000_000, time.Millisecond}, false},
		{"other direction regresses", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{130_000_000, 170_000_000, time.Millisecond}, false},
		{"latency worsens", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{130_000_000, 230_000_000, 3 * time.Millisecond}, false},
		{"missing upload", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{0, 230_000_000, time.Millisecond}, false},
		{"missing download", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{130_000_000, 0, time.Millisecond}, false},
		{"unknown target", PathServiceSample{100_000_000, 200_000_000, 2 * time.Millisecond}, PathServiceSample{}, false},
		{"unknown baseline", PathServiceSample{}, PathServiceSample{130_000_000, 230_000_000, time.Millisecond}, false},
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
