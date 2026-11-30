package predict

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestPredictorAssessMeasuredKeepsV1FeaturesAndFullRateRule(t *testing.T) {
	model := &MLP{} // tied logits predict healthy
	p := Predictor{Model: model}
	ring := []Observation{
		{RSSI: -50, TXRateKbps: 65535},
		{RSSI: -50, TXRateKbps: 20000},
	}
	got := p.AssessMeasured(ring, 20000, true, 120000)
	if !got.NNUsed || got.Rules.Triggered&RuleMCSCollapse == 0 || got.Class != SeverityDegrading {
		t.Fatalf("measured rule/model arbitration failed: %+v", got)
	}
	if got := p.AssessMeasured(ring, 0, false, 120000); got.Rules.Triggered&RuleMCSCollapse != 0 {
		t.Fatalf("missing measured rate collapsed: %+v", got)
	}
}

// TestAssessRulesOnly verifies that without an NN model, rules alone
// determine the verdict.
func TestAssessRulesOnly(t *testing.T) {
	p := &Predictor{Model: nil}

	ring := []Observation{
		{RSSI: -40, TXPackets: 100, TXRateKbps: 12000},
		{RSSI: -80, TXPackets: 200, InactiveMs: 5000, TXRateKbps: 12000},
	}

	a := p.Assess(ring)

	if a.NNUsed {
		t.Error("NN should not be used when Model is nil")
	}
	if a.Class != SeverityFailing {
		t.Errorf("class = %d, want %d (rules detect failing)", a.Class, SeverityFailing)
	}
	// weak_rssi and silence should both fire.
	if a.Rules.Triggered&RuleWeakRSSI == 0 {
		t.Error("weak_rssi rule should fire")
	}
	if a.Rules.Triggered&RuleSilence == 0 {
		t.Error("silence rule should fire")
	}
}

// TestAssessHealthyRulesTriggersNN verifies that when rules report
// healthy and a model is loaded, the NN is consulted.
func TestAssessHealthyRulesTriggersNN(t *testing.T) {
	// Build a model that always predicts class 2 (failing):
	// All weights zero except W3[2][0] = 256 and a positive path through.
	var m MLP
	m.B1[0] = 128 // positive bias → h1[0] > 0 after ReLU
	m.W2[0][0] = 256
	m.W3[2][0] = 256 // only output 2 gets a positive contribution

	p := &Predictor{Model: &m}

	ring := []Observation{
		{RSSI: -40, TXRateKbps: 12000, TXPackets: 100},
		{RSSI: -42, TXRateKbps: 12000, TXPackets: 200, TXRetries: 1, TXFailed: 0, InactiveMs: 50},
	}

	a := p.Assess(ring)

	if !a.NNUsed {
		t.Error("NN should be consulted when rules are healthy")
	}
	if a.Class != 2 {
		t.Errorf("class = %d, want 2 (NN predicts failing)", a.Class)
	}
	if a.Logits[2] <= a.Logits[0] || a.Logits[2] <= a.Logits[1] {
		t.Errorf("logit[2] should be highest: %v", a.Logits)
	}
}

// TestAssessRulesOverrideNN verifies that when rules fire, the NN is
// not consulted even if a model is loaded.
func TestAssessRulesOverrideNN(t *testing.T) {
	var m MLP
	m.B1[0] = 128
	m.W2[0][0] = 256
	m.W3[0][0] = 256 // NN would predict healthy

	p := &Predictor{Model: &m}

	ring := []Observation{
		{RSSI: -40, TXPackets: 100},
		{RSSI: -80, InactiveMs: 5000, TXPackets: 200}, // triggers rules
	}

	a := p.Assess(ring)

	if a.NNUsed {
		t.Error("NN should not be used when rules fire")
	}
	if a.Class != SeverityFailing {
		t.Errorf("class = %d, want %d (rules override)", a.Class, SeverityFailing)
	}
}

func TestAssessModelCanEscalateDegradingRule(t *testing.T) {
	var m MLP
	m.B3[2] = 256 // model predicts failing
	p := &Predictor{Model: &m}
	ring := []Observation{{RSSI: -76, TXRateKbps: 10000}, {RSSI: -77, TXRateKbps: 10000}}
	a := p.Assess(ring)
	if a.Rules.Severity != SeverityDegrading || !a.NNUsed || a.Class != SeverityFailing {
		t.Fatalf("mild rule should be escalated by model: %+v", a)
	}
}

// TestAssessSingleObservation verifies behavior with one sample.
func TestAssessSingleObservation(t *testing.T) {
	p := &Predictor{Model: nil}

	ring := []Observation{
		{RSSI: -50, TXRateKbps: 12000},
	}

	a := p.Assess(ring)

	// Single sample, previous=current, no deltas → no rules should fire
	// (RSSI -50 is above -75, no silence, etc.)
	if a.Rules.Triggered != 0 {
		t.Errorf("unexpected rules fired on single healthy sample: %08b", a.Rules.Triggered)
	}
	if a.Class != SeverityHealthy {
		t.Errorf("class = %d, want 0 (healthy)", a.Class)
	}
}

// TestAssessEmptyRing verifies behavior with no data.
func TestAssessEmptyRing(t *testing.T) {
	p := &Predictor{Model: nil}
	a := p.Assess(nil)
	if a.Class != SeverityHealthy {
		t.Errorf("class = %d, want 0 (healthy for empty ring)", a.Class)
	}
}

// TestAssessMaxTXRateUpdate verifies that MaxTXRate is updated.
func TestAssessMaxTXRateUpdate(t *testing.T) {
	p := &Predictor{Model: nil}

	ring := []Observation{
		{RSSI: -40, TXRateKbps: 8000, TXPackets: 100},
		{RSSI: -42, TXRateKbps: 12000, TXPackets: 200},
	}

	p.Assess(ring)

	if p.MaxTXRate != 12000 {
		t.Errorf("MaxTXRate = %d, want 12000", p.MaxTXRate)
	}
}

// TestLoadWeightsRoundTrip writes weights, loads them, and verifies
// exact match.
func TestLoadWeightsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "weights.bin")

	// Build a model with known non-zero weights.
	var orig MLP
	orig.W1[0][0] = 256
	orig.W1[5][3] = -128
	orig.B1[0] = 64
	orig.W2[0][0] = 512
	orig.B2[7] = -32
	orig.W3[2][7] = 1000
	orig.B3[1] = -500

	if err := saveWeights(path, &orig); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadWeights(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil {
		t.Fatal("LoadWeights returned nil for existing file")
	}

	// Verify every weight matches.
	for i := range orig.W1 {
		for j := range orig.W1[i] {
			if loaded.W1[i][j] != orig.W1[i][j] {
				t.Fatalf("W1[%d][%d] = %d, want %d", i, j, loaded.W1[i][j], orig.W1[i][j])
			}
		}
	}
	for i := range orig.B1 {
		if loaded.B1[i] != orig.B1[i] {
			t.Fatalf("B1[%d] = %d, want %d", i, loaded.B1[i], orig.B1[i])
		}
	}
	for i := range orig.W2 {
		for j := range orig.W2[i] {
			if loaded.W2[i][j] != orig.W2[i][j] {
				t.Fatalf("W2[%d][%d] = %d, want %d", i, j, loaded.W2[i][j], orig.W2[i][j])
			}
		}
	}
	for i := range orig.B2 {
		if loaded.B2[i] != orig.B2[i] {
			t.Fatalf("B2[%d] = %d, want %d", i, loaded.B2[i], orig.B2[i])
		}
	}
	for i := range orig.W3 {
		for j := range orig.W3[i] {
			if loaded.W3[i][j] != orig.W3[i][j] {
				t.Fatalf("W3[%d][%d] = %d, want %d", i, j, loaded.W3[i][j], orig.W3[i][j])
			}
		}
	}
	for i := range orig.B3 {
		if loaded.B3[i] != orig.B3[i] {
			t.Fatalf("B3[%d] = %d, want %d", i, loaded.B3[i], orig.B3[i])
		}
	}
}

// TestLoadWeightsMissing returns nil, nil for a missing file.
func TestLoadWeightsMissing(t *testing.T) {
	m, err := LoadWeights("/nonexistent/path/weights.bin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil {
		t.Fatal("expected nil MLP for missing file")
	}
}

// TestLoadWeightsWrongSize returns an error for a truncated file.
func TestLoadWeightsWrongSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "weights.bin")

	if err := os.WriteFile(path, make([]byte, 100), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := LoadWeights(path)
	if err == nil {
		t.Fatal("expected error for wrong file size")
	}
}

// saveWeights writes an MLP's weights to a binary file for testing.
func saveWeights(path string, m *MLP) error {
	data := make([]byte, weightsFileLen)
	off := 0

	for i := 0; i < Hidden1Size; i++ {
		for j := 0; j < InputSize; j++ {
			binary.LittleEndian.PutUint16(data[off:], uint16(m.W1[i][j]))
			off += 2
		}
	}
	for i := 0; i < Hidden1Size; i++ {
		binary.LittleEndian.PutUint16(data[off:], uint16(m.B1[i]))
		off += 2
	}
	for i := 0; i < Hidden2Size; i++ {
		for j := 0; j < Hidden1Size; j++ {
			binary.LittleEndian.PutUint16(data[off:], uint16(m.W2[i][j]))
			off += 2
		}
	}
	for i := 0; i < Hidden2Size; i++ {
		binary.LittleEndian.PutUint16(data[off:], uint16(m.B2[i]))
		off += 2
	}
	for i := 0; i < OutputSize; i++ {
		for j := 0; j < Hidden2Size; j++ {
			binary.LittleEndian.PutUint16(data[off:], uint16(m.W3[i][j]))
			off += 2
		}
	}
	for i := 0; i < OutputSize; i++ {
		binary.LittleEndian.PutUint16(data[off:], uint16(m.B3[i]))
		off += 2
	}

	return os.WriteFile(path, data, 0644)
}
