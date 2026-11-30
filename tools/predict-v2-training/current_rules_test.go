package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"wantasticmesh/internal/predict"
)

func TestCurrentSeverityUsesFullMeasuredRate(t *testing.T) {
	window := make([]predict.ObservationV2, 8)
	for i := range window {
		window[i] = predict.ObservationV2{
			Observation:   predict.Observation{RSSI: -50, TXRateKbps: 65535},
			TXRate100Kbps: 120000, HasTXRate: true,
		}
	}
	window[7].TXRate100Kbps = 20000
	window[7].TXRateKbps = 20000
	if got := currentSeverity(window); got != predict.SeverityDegrading {
		t.Fatalf("training teacher missed full-width collapse: %d", got)
	}
	window[7].HasTXRate = false
	window[7].TXRate100Kbps = 0
	window[7].TXRateKbps = 0
	if got := currentSeverity(window); got != predict.SeverityHealthy {
		t.Fatalf("training teacher treated missing rate as zero: %d", got)
	}
}

func TestImitationMaskAndEpisodeBoundaries(t *testing.T) {
	// Episode 0 has no failure counter. Episode 1 has a fixed missing-retry
	// interval at ticks 55..57. Both sides of that gap need seven warmup rows.
	var stream, output bytes.Buffer
	encoder := json.NewEncoder(&stream)
	for ep := 0; ep < 2; ep++ {
		for tick := 0; tick < 70; tick++ {
			row := reading{Episode: ep, Tick: tick, Cause: "stable", RetryPolicy: "original", RSSI: -55, Noise: -95, TxPHY: 1, RxPHY: 1, Goodput: .1}
			if err := encoder.Encode(row); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := evaluateCurrentRules(&stream, &output, predict.RuleStudent{}); err != nil {
		t.Fatal(err)
	}
	var report struct{ Total imitationCounts }
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	want := report.Total
	if want.Raw != 140 || want.Masked != 73 || want.Warmup != 14 || want.Scores != [3]int{53, 0, 0} || want.ScoredEpisodes != 1 || want.Episodes != 2 {
		t.Fatalf("unexpected eligible windows %+v", want)
	}
}
