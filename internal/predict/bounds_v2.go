package predict

import "errors"

// ClassBounds encloses each frozen logit for every feature vector in [lo, hi].
// Callers can certify a class if its lower bound exceeds every competing upper
// bound. Overlapping bounds leave the class unresolved. Inputs use the same
// fixed-point units and presence channels as Forward.
func (m *MLPV2) ClassBounds(lo, hi FeaturesV2) (lower, upper [OutputSize]int32, err error) {
	for i := range lo {
		if lo[i] > hi[i] {
			return lower, upper, errors.New("predict: reversed V2 feature interval")
		}
	}
	var h1lo, h1hi [Hidden1Size]int16
	for i, weights := range m.W1 {
		a, b := affineBoundsQ8(weights[:], lo[:], hi[:], m.B1[i])
		h1lo[i], h1hi[i] = reluQ8(a), reluQ8(b)
	}
	var h2lo, h2hi [Hidden2Size]int16
	for i, weights := range m.W2 {
		a, b := affineBoundsQ8(weights[:], h1lo[:], h1hi[:], m.B2[i])
		h2lo[i], h2hi[i] = reluQ8(a), reluQ8(b)
	}
	for i, weights := range m.W3 {
		a, b := affineBoundsQ8(weights[:], h2lo[:], h2hi[:], m.B3[i])
		lower[i], upper[i] = int32(a), int32(b)
	}
	return lower, upper, nil
}

func affineBoundsQ8(weights, lo, hi []int16, bias int16) (int64, int64) {
	a, b := int64(bias)<<8, int64(bias)<<8
	for i, w := range weights {
		left, right := lo[i], hi[i]
		if w < 0 {
			left, right = right, left
		}
		a += int64(w) * int64(left)
		b += int64(w) * int64(right)
	}
	return a >> 8, b >> 8
}
