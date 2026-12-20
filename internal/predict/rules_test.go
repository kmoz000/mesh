package predict

import "testing"

func TestCheckRulesWithTXRateFullWidthAndPresence(t *testing.T) {
	cur, prev := Observation{RSSI: -50, TXRateKbps: 20000}, Observation{RSSI: -50}
	if got := CheckRules(cur, prev, 65535); got.Triggered&RuleMCSCollapse != 0 {
		t.Fatal("legacy clamped rate unexpectedly detected the high-rate collapse")
	}
	if got := CheckRulesWithTXRate(cur, prev, 20000, true, 120000); got.Triggered&RuleMCSCollapse == 0 {
		t.Fatalf("120000 -> 20000 collapse missed: %+v", got)
	}
	if got := CheckRulesWithTXRate(cur, prev, 0, false, 120000); got.Triggered&RuleMCSCollapse != 0 {
		t.Fatalf("missing rate treated as zero: %+v", got)
	}
	if got := CheckRulesWithTXRate(cur, prev, 0, true, 120000); got.Triggered&RuleMCSCollapse == 0 {
		t.Fatalf("measured zero rate did not collapse: %+v", got)
	}
	if got := CheckRulesWithTXRate(cur, prev, 0, true, ^uint32(0)); got.Triggered&RuleMCSCollapse == 0 {
		t.Fatalf("full-width maximum overflowed: %+v", got)
	}
}

func TestCheckRulesWithTXRateNormalRangeParity(t *testing.T) {
	prev := Observation{RSSI: -50, TXPackets: 10}
	for _, maximum := range []uint16{0, 1, 100, 12000, 65535} {
		for _, current := range []uint16{0, 1, 25, 2000, 12000, 65535} {
			cur := Observation{RSSI: -50, TXRateKbps: current, TXPackets: 20}
			want := CheckRules(cur, prev, maximum)
			got := CheckRulesWithTXRate(cur, prev, uint32(current), true, uint32(maximum))
			if got != want {
				t.Fatalf("rate=%d max=%d: measured=%+v legacy=%+v", current, maximum, got, want)
			}
		}
	}
}

func TestRuleRSSIDrop(t *testing.T) {
	prev := Observation{RSSI: -40}
	cur := Observation{RSSI: -55} // dropped 15 dB

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleRSSIDrop == 0 {
		t.Error("rssi_drop should fire on 15 dB drop")
	}
	if r.Severity != SeverityFailing {
		t.Errorf("severity = %d, want %d (failing)", r.Severity, SeverityFailing)
	}
}

func TestRuleRSSIDropNotTriggered(t *testing.T) {
	prev := Observation{RSSI: -40}
	cur := Observation{RSSI: -50} // dropped 10 dB (below threshold)

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleRSSIDrop != 0 {
		t.Error("rssi_drop should not fire on 10 dB drop (threshold is >12)")
	}
}

func TestRuleRetrySpike(t *testing.T) {
	prev := Observation{TXRetries: 0, TXPackets: 0}
	cur := Observation{
		TXRetries: 500,
		TXPackets: 1000,
	}

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleRetrySpike == 0 {
		t.Error("retry_spike should fire at 50% retry ratio")
	}
	if r.Severity != SeverityDegrading {
		t.Errorf("severity = %d, want %d (degrading)", r.Severity, SeverityDegrading)
	}
}

func TestRuleRetrySpikeBelowMinPackets(t *testing.T) {
	prev := Observation{TXRetries: 0, TXPackets: 0}
	cur := Observation{
		TXRetries: 5,
		TXPackets: 5, // only 5 packets (< 10 minimum)
	}

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleRetrySpike != 0 {
		t.Error("retry_spike should not fire with <10 packets")
	}
}

func TestRuleFailSpike(t *testing.T) {
	prev := Observation{TXFailed: 0, TXPackets: 0}
	cur := Observation{
		TXFailed:  200,
		TXPackets: 1000,
	}

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleFailSpike == 0 {
		t.Error("fail_spike should fire at 20% fail ratio")
	}
	if r.Severity != SeverityFailing {
		t.Errorf("severity = %d, want %d (failing)", r.Severity, SeverityFailing)
	}
}

func TestRuleMCSCollapse(t *testing.T) {
	prev := Observation{}
	cur := Observation{TXRateKbps: 2000}
	maxRate := uint16(12000) // 25% = 3000; current 2000 < 3000

	r := CheckRules(cur, prev, maxRate)
	if r.Triggered&RuleMCSCollapse == 0 {
		t.Error("mcs_collapse should fire at 16% of max rate")
	}
	if r.Severity != SeverityDegrading {
		t.Errorf("severity = %d, want %d", r.Severity, SeverityDegrading)
	}
}

func TestRuleMCSCollapseZeroMax(t *testing.T) {
	prev := Observation{}
	cur := Observation{TXRateKbps: 100}

	r := CheckRules(cur, prev, 0) // no max → suppressed
	if r.Triggered&RuleMCSCollapse != 0 {
		t.Error("mcs_collapse should not fire when maxTXRate is 0")
	}
}

func TestRuleSilence(t *testing.T) {
	prev := Observation{}
	cur := Observation{InactiveMs: 5000}

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleSilence == 0 {
		t.Error("silence should fire at 5000ms")
	}
	if r.Severity != SeverityFailing {
		t.Errorf("severity = %d, want %d (failing)", r.Severity, SeverityFailing)
	}
}

func TestRuleWeakRSSI(t *testing.T) {
	prev := Observation{RSSI: -75} // same RSSI to avoid triggering rssi_drop
	cur := Observation{RSSI: -75}  // exactly at threshold

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleWeakRSSI == 0 {
		t.Error("weak_rssi should fire at -75 dBm")
	}
	if r.Severity != SeverityDegrading {
		t.Errorf("severity = %d, want %d (degrading)", r.Severity, SeverityDegrading)
	}
}

func TestRuleWeakRSSIAboveThreshold(t *testing.T) {
	prev := Observation{}
	cur := Observation{RSSI: -74} // above threshold

	r := CheckRules(cur, prev, 0)
	if r.Triggered&RuleWeakRSSI != 0 {
		t.Error("weak_rssi should not fire at -74 dBm")
	}
}

func TestRuleNoRulesFired(t *testing.T) {
	prev := Observation{RSSI: -40, TXPackets: 100}
	cur := Observation{
		RSSI:       -42,
		TXRateKbps: 12000,
		TXPackets:  200,
		TXRetries:  10,
		TXFailed:   1,
		InactiveMs: 100,
	}

	r := CheckRules(cur, prev, 12000)
	if r.Triggered != 0 {
		t.Errorf("expected no rules fired, got triggered=%08b", r.Triggered)
	}
	if r.Severity != SeverityHealthy {
		t.Errorf("severity = %d, want 0 (healthy)", r.Severity)
	}
}

func TestRuleSeverityEscalation(t *testing.T) {
	// weak_rssi (degrading) + silence (failing) → severity should be failing.
	prev := Observation{}
	cur := Observation{
		RSSI:       -80,
		InactiveMs: 5000,
	}

	r := CheckRules(cur, prev, 0)
	if r.Severity != SeverityFailing {
		t.Errorf("combined severity = %d, want %d (failing wins)", r.Severity, SeverityFailing)
	}
	if r.Triggered&RuleWeakRSSI == 0 || r.Triggered&RuleSilence == 0 {
		t.Errorf("both rules should fire, got triggered=%08b", r.Triggered)
	}
}

func TestSilenceRejectsStaleTimerOnlyForFreshMeasuredPeerRX(t *testing.T) {
	prev := Observation{RXBytes: 100, RXBytesBits: 64}
	for _, tt := range []struct {
		name   string
		delta  uint32
		width  uint8
		rx     uint64
		silent bool
	}{
		{"peer_received", 2000, 64, 101, false},
		{"no_traffic", 2000, 64, 100, true},
		{"counter_reset", 2000, 64, 99, true},
		{"counter_missing", 2000, 0, 101, true},
		{"counter_width_changed", 2000, 32, 101, true},
		{"unmeasured_time", 0, 64, 101, true},
		{"old_progress", 4500, 64, 101, true},
	} {
		current := Observation{InactiveMs: 12000, DeltaMs: tt.delta, RXBytesBits: tt.width, RXBytes: tt.rx}
		got := CheckRules(current, prev, 0)
		if (got.Triggered&RuleSilence != 0) != tt.silent {
			t.Errorf("%s: %+v", tt.name, got)
		}
	}
}
