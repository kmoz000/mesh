package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"wantasticmesh/internal/predict"
)

func TestMaskedFailureChangesOnlyOracle(t *testing.T) {
	var runs [2]maskedResult
	for variant := range runs {
		var stream, output bytes.Buffer
		enc := json.NewEncoder(&stream)
		for tick := 0; tick < 27; tick++ {
			row := reading{Tick: tick, Cause: "stable", RSSI: -48, Noise: -95, TxPHY: 1, RxPHY: 1, Goodput: .1}
			if variant == 1 && gapAge(0, tick) > 0 {
				row.Failure = 1
			}
			if err := enc.Encode(row); err != nil {
				t.Fatal(err)
			}
		}
		if err := evaluateMaskedFallback(&stream, &output, predict.RuleStudent{}); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(output.Bytes(), &runs[variant]); err != nil {
			t.Fatal(err)
		}
	}
	for _, age := range []string{"1", "2", "3"} {
		a, b := runs[0].ByAge[age], runs[1].ByAge[age]
		// The true class changes from healthy to failing, with identical
		// visible values. Every prediction must stay in the same column.
		if a.Rows != 1 || b.Rows != 1 || b.TeacherChanges != 1 || a.TeacherChanges != 0 ||
			a.Frozen[0] != b.Frozen[2] || a.LastTeacher[0] != b.LastTeacher[2] || a.Retained[0] != b.Retained[2] || a.Constrained[0] != b.Constrained[2] {
			t.Fatalf("hidden failure count leaked at age %s: %+v %+v", age, a, b)
		}
	}
	if runs[1].VisibleTeacherExamples != 17 || runs[1].Masked != 3 || runs[1].WarmingUp != 7 {
		t.Fatalf("unexpected label visibility %+v", runs[1])
	}
}

func TestMaskedFallbackVisibleDropFloorUsesSameOracle(t *testing.T) {
	var stream, output bytes.Buffer
	enc := json.NewEncoder(&stream)
	for tick := 0; tick < 27; tick++ {
		row := reading{Tick: tick, Cause: "stable", RSSI: -48, Noise: -95, TxPHY: 1, RxPHY: 1, Goodput: .1}
		if gapAge(0, tick) > 0 {
			row.RSSI = -65
		}
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := evaluateMaskedFallback(&stream, &output, predict.RuleStudent{}); err != nil {
		t.Fatal(err)
	}
	var got maskedResult
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	score := got.ByScenario["stable"]
	if score.Rows != 3 || score.FloorRaised == 0 {
		t.Fatalf("visible signal drop failed to lift raw student: %+v", score)
	}
	for _, age := range []string{"1", "2", "3"} {
		s := got.ByAge[age]
		if s.Constrained[2][0] != 0 {
			t.Fatalf("floor allowed healthy on visible drop at age %s: %+v", age, s)
		}
	}
}
