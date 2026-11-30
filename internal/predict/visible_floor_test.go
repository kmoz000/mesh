package predict

import "testing"

func floorWindow() []ObservationV2 {
	w := make([]ObservationV2, 8)
	for i := range w {
		w[i] = ObservationV2{
			Observation:   Observation{DeltaMs: 2000, RSSI: -45, TXPackets: uint32(100 + 20*i), TXRetries: uint32(10 + i), TXFailed: uint32(i), TXRateKbps: 24020, RXBytesBits: 64},
			TXRate100Kbps: 24020, HasTXRate: true, HasTXPackets: true, HasTXRetries: true,
			HasTXFailed: i != 7, HasRXBytes: true,
		}
	}
	return w
}

func TestVisibleSeverityFloorIgnoresHiddenFailure(t *testing.T) {
	w := floorWindow()
	w[7].TXFailed = 0
	a := VisibleSeverityFloor(w, true)
	w[7].TXFailed = ^uint32(0)
	b := VisibleSeverityFloor(w, true)
	if a != b || b.Severity != SeverityHealthy || b.Triggered&RuleFailSpike != 0 {
		t.Fatalf("hidden failure leaked: %+v %+v", a, b)
	}
}

func TestVisibleSeverityFloorUsesOnlyPresentEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func([]ObservationV2)
		want RuleResult
	}{
		{"retry", func(w []ObservationV2) { w[7].TXRetries += 12 }, RuleResult{RuleRetrySpike, SeverityDegrading}},
		{"drop", func(w []ObservationV2) { w[7].RSSI = -60 }, RuleResult{RuleRSSIDrop, SeverityFailing}},
		{"weak", func(w []ObservationV2) { w[7].RSSI = -80 }, RuleResult{RuleRSSIDrop | RuleWeakRSSI, SeverityFailing}},
		{"rate", func(w []ObservationV2) { w[7].TXRate100Kbps = 1000 }, RuleResult{RuleMCSCollapse, SeverityDegrading}},
		{"missing rate", func(w []ObservationV2) { w[7].TXRate100Kbps = 0; w[7].HasTXRate = false }, RuleResult{}},
		{"missing RX cannot confirm silence", func(w []ObservationV2) { w[7].HasRXBytes = false; w[7].InactiveMs = 5001 }, RuleResult{}},
		{"ongoing RX contradicts silence", func(w []ObservationV2) { w[7].RXBytes++; w[7].InactiveMs = 5001 }, RuleResult{}},
		{"silence", func(w []ObservationV2) { w[7].InactiveMs = 5001 }, RuleResult{RuleSilence, SeverityFailing}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := floorWindow()
			tc.edit(w)
			if got := VisibleSeverityFloor(w, true); got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
	w := floorWindow()
	w[7].RSSI = -80
	if got := VisibleSeverityFloor(w, false); got != (RuleResult{}) {
		t.Fatalf("missing signal made a floor: %+v", got)
	}
	w = floorWindow()
	w[7].TXRetries += 12
	w[7].HasTXRetries = false
	if got := VisibleSeverityFloor(w, true); got != (RuleResult{}) {
		t.Fatalf("missing retry made a floor: %+v", got)
	}
}
