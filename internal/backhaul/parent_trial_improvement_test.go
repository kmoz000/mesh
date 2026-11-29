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
		{"goodput improves", PathServiceSample{100_000_000, 2 * time.Millisecond}, PathServiceSample{125_000_000, 2 * time.Millisecond}, true},
		{"goodput flat", PathServiceSample{100_000_000, 2 * time.Millisecond}, PathServiceSample{105_000_000, time.Millisecond}, false},
		{"latency worsens", PathServiceSample{100_000_000, 2 * time.Millisecond}, PathServiceSample{130_000_000, 3 * time.Millisecond}, false},
		{"unknown target", PathServiceSample{100_000_000, 2 * time.Millisecond}, PathServiceSample{}, false},
		{"unknown baseline", PathServiceSample{}, PathServiceSample{130_000_000, time.Millisecond}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeParentTrial()
			gain := &MeasuredParentImprovement{Sampler: fixedServiceSampler{tc.old, tc.target}}
			result := RunParentTrial(f, ParentTrialTarget{Association: newParent,
				Deadline: time.Second, Improvement: gain})
			if result.Applied != tc.apply ||
				(!tc.apply && tc.old.GoodputBps != 0 && !result.Restored) ||
				(!tc.apply && tc.old.GoodputBps == 0 && f.joins != 0) {
				t.Fatalf("result=%+v joins=%d", result, f.joins)
			}
		})
	}
}
