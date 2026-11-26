// Package predict implements per-link quality prediction for wmeshd.
// It combines a rule-based detector with a small integer-only MLP to
// classify backhaul links as healthy, degrading or failing.
//
// All arithmetic is integer: weights are int16 (Q8.8 fixed-point),
// accumulators are int64 to avoid overflow on extreme valid weights, and no float type appears anywhere. This
// guarantees deterministic, bit-exact results across all Go platforms
// and avoids FPU dependencies on the target Cortex-A53/A73.
package predict

// Network topology constants.
const (
	InputSize   = 17
	Hidden1Size = 16
	Hidden2Size = 8
	OutputSize  = 3
)

// MLP is a fixed-topology 17→16→8→3 multilayer perceptron with int16
// weights. All weights and biases are Q8.8 fixed-point: the real value
// is the stored int16 divided by 256.
type MLP struct {
	W1 [Hidden1Size][InputSize]int16 // input → hidden1
	B1 [Hidden1Size]int16
	W2 [Hidden2Size][Hidden1Size]int16 // hidden1 → hidden2
	B2 [Hidden2Size]int16
	W3 [OutputSize][Hidden2Size]int16 // hidden2 → output
	B3 [OutputSize]int16
}

// Forward runs integer-only inference. Input features are Q8.8 fixed-point
// (real value × 256). Returns 3 output logits as int32; the class with the
// highest logit is the prediction.
//
// Fixed-point convention:
//   - Inputs and weights are Q8.8 (fractional bits = 8).
//   - Each multiply produces a Q16.16 product in int64.
//   - After accumulating all products + bias (bias is added as int64(b)<<8
//     so it has the same Q16.16 scale), the sum is right-shifted by 8 to
//     return to Q8.8 for the next layer.
//   - ReLU: negative values are clamped to zero.
//   - The output layer is shifted the same way for uniformity; argmax is
//     invariant to this choice.
//
// Class 0 = healthy, 1 = degrading, 2 = failing.
func (m *MLP) Forward(input [InputSize]int16) [OutputSize]int32 {
	// Layer 1: input → hidden1 (ReLU).
	var h1 [Hidden1Size]int16
	for i := 0; i < Hidden1Size; i++ {
		acc := int64(m.B1[i]) << 8 // bias at Q16.16 scale
		for j := 0; j < InputSize; j++ {
			acc += int64(m.W1[i][j]) * int64(input[j])
		}
		acc >>= 8 // back to Q8.8
		if acc < 0 {
			acc = 0
		}
		if acc > 32767 {
			acc = 32767
		}
		h1[i] = int16(acc)
	}

	// Layer 2: hidden1 → hidden2 (ReLU).
	var h2 [Hidden2Size]int16
	for i := 0; i < Hidden2Size; i++ {
		acc := int64(m.B2[i]) << 8
		for j := 0; j < Hidden1Size; j++ {
			acc += int64(m.W2[i][j]) * int64(h1[j])
		}
		acc >>= 8
		if acc < 0 {
			acc = 0
		}
		if acc > 32767 {
			acc = 32767
		}
		h2[i] = int16(acc)
	}

	// Layer 3: hidden2 → output (no activation).
	var out [OutputSize]int32
	for i := 0; i < OutputSize; i++ {
		acc := int64(m.B3[i]) << 8
		for j := 0; j < Hidden2Size; j++ {
			acc += int64(m.W3[i][j]) * int64(h2[j])
		}
		out[i] = int32(acc >> 8) // Q8.8 for uniformity; bound is below int32 maximum
	}

	return out
}

// Argmax returns the index of the highest logit.
func Argmax(logits [OutputSize]int32) uint8 {
	best := 0
	for i := 1; i < OutputSize; i++ {
		if logits[i] > logits[best] {
			best = i
		}
	}
	return uint8(best)
}
