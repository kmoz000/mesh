// Package rfqual provides a deterministic integer-arithmetic link quality
// scorer for wmeshd's coordination engine. Every computation is int32; no
// floating point is used, so the result is identical across all 8 target
// architectures (arm, aarch64, mips, mipsel, x86_64, …).
package rfqual

// Score computes a composite link quality score in the range [0, 10000].
// All arithmetic is int32 — no floating point, identical across all
// architectures.
//
// Inputs:
//   - snrDB: signal-to-noise ratio in dB (typically 0–50 for Wi-Fi)
//   - txRateKbps: TX PHY rate in kbps (0–65535)
//   - busyPct: channel busy fraction 0–255 (a uint8 from the radio report)
//   - retryPermil: retry ratio in per-mille 0–250 (clamped at 250)
//
// The practical ceiling is below 10000 because txRateKbps as uint16 caps
// rate_score at 655 (65535/100). With a perfect 40 dB SNR, idle channel and
// zero retries the maximum composite is ~5327.
func Score(snrDB int8, txRateKbps uint16, busyPct uint8, retryPermil uint8) int32 {
	// 1. SNR contribution: 10 dB floor, 40 dB range → 0–10000.
	snr := int32(snrDB) - 10
	snr = clamp32(snr, 0, 40)
	snrScore := snr * 250 // 0–10000

	// 2. Rate contribution: kbps / 100, capped at 10000.
	rateScore := clamp32(int32(txRateKbps)/100, 0, 10000)

	// 3. Channel free fraction: 255 − busy.
	freePct := int32(255) - int32(busyPct) // 0–255

	// 4. Retry penalty: 1000 − clamp(retryPermil*4, 0, 1000).
	retryPenalty := clamp32(int32(retryPermil)*4, 0, 1000)
	retryFactor := int32(1000) - retryPenalty // 0–1000

	// 5. Composite: (snr/2 + rate/2) * free/255 * retryFactor/1000.
	//    Max intermediate: 10000 * 255 / 255 * 1000 / 1000 = 10000.
	//    Actual max with uint16 rate: (10000/2 + 655/2) = 5327 → 5327.
	composite := (snrScore/2 + rateScore/2) * freePct / 255 * retryFactor / 1000
	return composite
}

// ShouldSwitch returns true when the candidate link score exceeds the current
// score by at least hysteresis points, preventing flapping between links of
// similar quality.
func ShouldSwitch(currentScore, candidateScore, hysteresis int32) bool {
	return candidateScore-currentScore >= hysteresis
}

// clamp32 restricts v to [lo, hi].
func clamp32(v, lo, hi int32) int32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
