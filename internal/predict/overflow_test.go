package predict

import "testing"

func TestExtremeCountersSaturate(t *testing.T) {
	prev := Observation{TXPackets: 100, TXRetries: 100, TXFailed: 100}
	cur := Observation{TXPackets: 111, TXRetries: 0xfffffff0, TXFailed: 0xfffffff0,
		TXBytes: ^uint64(0), RXBytes: ^uint64(0), TXDurationUs: ^uint64(0), RXDurationUs: ^uint64(0),
		InactiveMs: ^uint32(0)}
	features := Extract([]Observation{prev, cur})
	for _, idx := range []int{4, 5, 10, 11, 12, 13, 14} {
		if features[idx] != q8one {
			t.Errorf("feature %d = %d, want saturation", idx, features[idx])
		}
	}
	rules := CheckRules(cur, prev, 0)
	if rules.Triggered&(RuleRetrySpike|RuleFailSpike) != RuleRetrySpike|RuleFailSpike {
		t.Fatalf("counter spike hidden by overflow: %#x", rules.Triggered)
	}
}

func TestExtremeWeightsDoNotOverflow(t *testing.T) {
	var model MLP
	var input [InputSize]int16
	for j := range input {
		input[j] = 256
	}
	for i := range model.W1 {
		for j := range model.W1[i] {
			model.W1[i][j] = 32767
		}
	}
	for i := range model.W2 {
		for j := range model.W2[i] {
			model.W2[i][j] = 32767
		}
	}
	for i := range model.W3 {
		for j := range model.W3[i] {
			model.W3[i][j] = 32767
		}
	}
	for _, logit := range model.Forward(input) {
		if logit <= 0 {
			t.Fatalf("positive weights produced wrapped logit %d", logit)
		}
	}
}
