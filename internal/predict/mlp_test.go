package predict

import "testing"

// TestForwardDeterminism runs the same input twice and verifies identical output.
func TestForwardDeterminism(t *testing.T) {
	m := identityWeights()
	input := [InputSize]int16{
		256, -128, 64, 0, 200, 100, 0, 180, -50, 150,
		30, 100, 100, 50, 50, 128, 64,
	}

	a := m.Forward(input)
	b := m.Forward(input)

	for i := 0; i < OutputSize; i++ {
		if a[i] != b[i] {
			t.Fatalf("non-deterministic: logit[%d] = %d then %d", i, a[i], b[i])
		}
	}
}

// TestForwardKnownWeights builds weights where the exact integer result
// is hand-computable: each hidden1 neuron copies one input (weight=256=1.0,
// rest zero), hidden2 sums pairs, output sums all hidden2.
func TestForwardKnownWeights(t *testing.T) {
	var m MLP

	// Layer 1: neuron i copies input i (for i < 16). Weight = 256 (1.0 in Q8.8).
	// Remaining neuron 15 copies input 16.
	for i := 0; i < Hidden1Size; i++ {
		m.W1[i][i] = 256 // 1.0
		// all other weights and biases remain 0
	}
	// h1[i] after forward: input[i] passed through ReLU and scaled.
	// acc = 0 + 256*input[i] (Q16.16), >> 8 = input[i] (Q8.8), ReLU applied.

	// Layer 2: neuron j sums h1[2j] + h1[2j+1].
	for j := 0; j < Hidden2Size; j++ {
		m.W2[j][2*j] = 256
		m.W2[j][2*j+1] = 256
	}
	// h2[j] = (h1[2j] + h1[2j+1]) after >> 8.
	// acc = 256*h1[2j] + 256*h1[2j+1] (Q16.16), >> 8 = h1[2j]+h1[2j+1].

	// Layer 3: each output sums all hidden2 neurons.
	for i := 0; i < OutputSize; i++ {
		for j := 0; j < Hidden2Size; j++ {
			m.W3[i][j] = 256
		}
	}

	// Input: all 128 (0.5 in Q8.8), except input[1] = -128 (should be zeroed by ReLU in h1[1]).
	var input [InputSize]int16
	for i := range input {
		input[i] = 128
	}
	input[1] = -128 // will be ReLU'd to 0

	logits := m.Forward(input)

	// Derivation:
	// W1[i][i]=256 copies input[i]. input[16] has no W1 path (only 16 hidden neurons).
	// h1 = [128, 0(ReLU), 128, 128, 128, 128, 128, 128, 128, 128, 128, 128, 128, 128, 128, 128]
	//
	// h2[0] = (256*128 + 256*0) >> 8 = 128
	// h2[1..7] = (256*128 + 256*128) >> 8 = 256
	//
	// Each output = (256*128 + 256*256*7) >> 8 = (32768 + 458752) >> 8 = 1920.

	expected := int32(1920)
	for i := 0; i < OutputSize; i++ {
		if logits[i] != expected {
			t.Errorf("logit[%d] = %d, want %d", i, logits[i], expected)
		}
	}

	// All logits equal → argmax picks 0 (first).
	if got := Argmax(logits); got != 0 {
		t.Errorf("Argmax = %d, want 0", got)
	}
}

// TestForwardReLU verifies that negative hidden values are zeroed.
func TestForwardReLU(t *testing.T) {
	var m MLP
	// Single connection: W1[0][0] = -256 (−1.0).
	m.W1[0][0] = -256
	// W3[0][0] = 256 so we can read h2[0] in the output.
	m.W2[0][0] = 256
	m.W3[0][0] = 256

	var input [InputSize]int16
	input[0] = 128 // positive input, negative weight → negative pre-activation

	logits := m.Forward(input)

	// h1[0] = (-256 * 128) >> 8 = -128 → ReLU → 0.
	// Everything downstream is 0.
	for i := 0; i < OutputSize; i++ {
		if logits[i] != 0 {
			t.Errorf("logit[%d] = %d, want 0 (ReLU should zero negative)", i, logits[i])
		}
	}
}

// TestForwardBias verifies that biases propagate correctly.
func TestForwardBias(t *testing.T) {
	var m MLP
	// Set only B1[0] = 128 (0.5), all weights zero.
	m.B1[0] = 128
	m.W2[0][0] = 256
	m.W3[0][0] = 256

	var input [InputSize]int16 // all zero

	logits := m.Forward(input)

	// h1[0]: acc = 128 << 8 = 32768 (Q16.16), >> 8 = 128. ReLU: 128.
	// h2[0]: acc = 0 (B2=0) + 256*128 = 32768, >> 8 = 128. ReLU: 128.
	// out[0]: acc = 0 + 256*128 = 32768, >> 8 = 128.
	if logits[0] != 128 {
		t.Errorf("logit[0] = %d, want 128", logits[0])
	}
}

// TestArgmax verifies class selection.
func TestArgmax(t *testing.T) {
	tests := []struct {
		logits [3]int32
		want   uint8
	}{
		{[3]int32{100, 200, 50}, 1},
		{[3]int32{-10, -20, -5}, 2},
		{[3]int32{300, 300, 300}, 0}, // tie → first
		{[3]int32{0, 0, 1}, 2},
	}

	for _, tt := range tests {
		got := Argmax(tt.logits)
		if got != tt.want {
			t.Errorf("Argmax(%v) = %d, want %d", tt.logits, got, tt.want)
		}
	}
}

// identityWeights builds an MLP where each layer passes through the
// first min(in,out) neurons with weight 1.0 (256).
func identityWeights() *MLP {
	var m MLP
	for i := 0; i < Hidden1Size; i++ {
		if i < InputSize {
			m.W1[i][i] = 256
		}
	}
	for i := 0; i < Hidden2Size; i++ {
		if i < Hidden1Size {
			m.W2[i][i] = 256
		}
	}
	for i := 0; i < OutputSize; i++ {
		if i < Hidden2Size {
			m.W3[i][i] = 256
		}
	}
	return &m
}
