package predict

// InactivityBounds describes a V2 window with no current station inactivity
// reading. AtZero is the lower endpoint, never a measured feature vector.
// All coordinates except 10 are fixed. Inactivity spans all Q8 codes 0..256.
type InactivityBounds struct {
	AtZero         FeaturesV2         `json:"features_at_zero_age_q8_8"`
	Lower          *[OutputSize]int32 `json:"lower_logits_q8_8,omitempty"`
	Upper          *[OutputSize]int32 `json:"upper_logits_q8_8,omitempty"`
	CertifiedClass *uint8             `json:"certified_class,omitempty"`
}

func BoundInactivity(f FeaturesV2, model *MLPV2) InactivityBounds {
	f[10] = 0
	result := InactivityBounds{AtZero: f}
	if model == nil {
		return result
	}
	hi := f
	hi[10] = 256
	// Both endpoints were constructed here in ascending order.
	loLogits, hiLogits, _ := model.ClassBounds(f, hi)
	result.Lower, result.Upper = &loLogits, &hiLogits
	class, ok := strictlySeparated(loLogits, hiLogits)
	if !ok {
		// Interval arithmetic can lose correlations between hidden neurons.
		// Refine the single missing coordinate in blocks, and evaluate each
		// remaining integer code only in blocks whose bounds still overlap.
		atZero := model.Forward(f)
		class, ok = strictlySeparated(atZero, atZero)
		for start := int16(0); ok && start <= 256; start += 32 {
			f[10], hi[10] = start, min(start+31, 256)
			blockLo, blockHi, _ := model.ClassBounds(f, hi)
			if winner, decided := strictlySeparated(blockLo, blockHi); decided {
				ok = winner == class
				continue
			}
			for ; ok && f[10] <= hi[10]; f[10]++ {
				point := model.Forward(f)
				winner, decided := strictlySeparated(point, point)
				ok = decided && winner == class
			}
		}
	}
	if ok {
		result.CertifiedClass = &class
	}
	return result
}

func strictlySeparated(lo, hi [OutputSize]int32) (uint8, bool) {
	for i, low := range lo {
		if low > hi[(i+1)%OutputSize] && low > hi[(i+2)%OutputSize] {
			return uint8(i), true
		}
	}
	return 0, false
}
