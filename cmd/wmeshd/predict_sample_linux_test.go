//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"wantasticmesh/internal/predict"
)

func TestPredictSampleRejectsInvalidArgsBeforeRadioAccess(t *testing.T) {
	for _, args := range [][]string{
		{"-interface", "lo", "-peer", "00:00:00:00:00:00", "-model", "missing"},
		{"-interface", "lo", "-peer", "01:00:00:00:00:01", "-model", "missing"},
		{"-interface", "lo", "-peer", "02:00:00:00:00:01", "-model", "missing", "-samples", "7"},
		{"-interface", "lo", "-peer", "02:00:00:00:00:01", "-model", "missing", "-samples", "1801"},
	} {
		if err := runPredictSample(args, io.Discard); err == nil || !strings.Contains(err.Error(), "need an interface") {
			t.Fatalf("invalid arguments %v reached system access: %v", args, err)
		}
	}
}

func TestPredictSampleGapCensorsAndResetsHistory(t *testing.T) {
	var trace bytes.Buffer
	model := &predict.MLPV2{}
	tracker := linkHealthTracker{
		shadowModel: model,
		shadowTrace: &trace,
		shadowRows:  8,
		links: map[linkHealthKey]*linkHealthState{
			{radio: 1}: {samples: make([]predict.Observation, 8), v2Samples: make([]predict.ObservationV2, 8)},
		},
	}
	resetPredictSampleHistory(&tracker)
	if tracker.links != nil || tracker.shadowRows != 0 || tracker.shadowModel != model || tracker.shadowTrace != &trace {
		t.Fatal("gap retained predictor history or discarded frozen model binding")
	}
	var out bytes.Buffer
	if err := emitPredictSampleGap(json.NewEncoder(&out), "boot", "csta5", 227, 9, 1234, 0.5, "peer_rssi_unavailable"); err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row["kind"] != "missing_peer" || row["sample_index"] != float64(9) || row["reason"] != "peer_rssi_unavailable" {
		t.Fatalf("missing gap identity: %v", row)
	}
	if _, ok := row["rf"]; ok {
		t.Fatal("a missing peer must not carry an RF score")
	}
}
