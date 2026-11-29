package predict

// Q8.8 fixed-point helpers. The real value is stored as int16(real * 256).
// For example 1.0 = 256, 0.5 = 128, -1.0 = -256.
const (
	q8one  = 256 // 1.0 in Q8.8
	q8half = 128 // 0.5 in Q8.8 (neutral midpoint for missing features)

	// maxTXRate100Kbps is the EHT maximum in 100 kbps units (2.4 Gbps).
	// TXRateKbps and RXRateKbps in Observation are actually in 100 kbps
	// units to fit uint16. The plan's normalization denominator is 24010.
	maxTXRate100Kbps = 24010

	// tickDeltaMs is the fallback interval for callers that do not provide the
	// measured elapsed time in Observation.DeltaMs.
	tickDeltaMs = 2000

	// ewmAlpha is 0.3 in Q8.8 ≈ 77. ewmOneMinusAlpha = 256 - 77 = 179.
	ewmAlpha         = 77
	ewmOneMinusAlpha = 179

	// varianceWindow is the number of samples used for RSSI variance.
	varianceWindow = 8
)

// Features holds the 17 normalized Q8.8 input features for one link.
//
// Index mapping (matches the task specification):
//
//	 0  RSSI normalized:          (rssi + 30) / 70, clamped [0, 256]
//	 1  RSSI delta:               (current - previous) / 30, clamped [-256, 256]
//	 2  RSSI EWM:                 EWM(α=0.3) normalized same as 0
//	 3  RSSI variance:            var(last 8 samples) / 49 (≈ /0.01 in normalized space)
//	 4  TX retry ratio:           ΔTxRetries / ΔTxPackets, [0, 256]
//	 5  TX fail ratio:            ΔTxFailed / ΔTxPackets, [0, 256]
//	 6  RX retry ratio:           always 0 (not available from driver)
//	 7  TX bitrate normalized:    rate / 24010, [0, 256]
//	 8  TX bitrate delta:         (current - previous) / 24010, [-256, 256]
//	 9  RX bitrate normalized:    rate / 24010, [0, 256]
//	10  Inactive ms normalized:   ms / 10000, [0, 256]
//	11  TX byte rate:             ΔTxBytes / (Δt * 1e6), [0, 256] (rate / 1 GB/s)
//	12  RX byte rate:             ΔRxBytes / (Δt * 1e6), [0, 256]
//	13  TX duration fraction:     ΔTxDurationUs / (Δt * 1000), [0, 256]
//	14  RX duration fraction:     ΔRxDurationUs / (Δt * 1000), [0, 256]
//	15  Survey noise normalized:  (noise + 60) / 50, [0, 256]
//	16  Channel busy fraction:    BusyPct / 255, [0, 256]
type Features [InputSize]int16

// Observation holds one station/survey sample for a single backhaul link.
// Counter fields (TXRetries, TXFailed, TXPackets, TXBytes, RXBytes,
// TXDurationUs, RXDurationUs) are cumulative; the feature extractor
// computes deltas between consecutive observations.
//
// TXRateKbps and RXRateKbps are in units of 100 kbps (not kbps) so that
// the EHT maximum (2.4 Gbps = 24010 × 100 kbps) fits in uint16.
type Observation struct {
	DeltaMs      uint32 // elapsed time since previous sample; 0 uses tickDeltaMs
	RSSI         int8   // dBm (negative; e.g. -55)
	NoiseDBm     int8   // dBm
	TXRateKbps   uint16 // 100 kbps units
	RXRateKbps   uint16 // 100 kbps units
	TXRetries    uint32
	TXFailed     uint32
	TXPackets    uint32
	BusyPct      uint8 // 0–255
	InactiveMs   uint32
	TXBytes      uint64
	RXBytes      uint64
	TXBytesBits  uint8 // 32 or 64; zero means legacy full-width input
	RXBytesBits  uint8
	TXDurationUs uint64
	RXDurationUs uint64
}

// Extract computes 17 Q8.8 features from a ring of observations.
// ring[len(ring)-1] is the newest sample. The ring must have at least
// one entry; with fewer samples than a feature requires, that feature
// is set to the neutral midpoint (128 = 0.5 in Q8.8).
func Extract(ring []Observation) Features {
	return ExtractV1(ring)
}

// ExtractV1 preserves the exact 17 inputs expected by version-1 weights.
func ExtractV1(ring []Observation) Features {
	var f Features
	n := len(ring)
	if n == 0 {
		for i := range f {
			f[i] = q8half
		}
		return f
	}

	cur := &ring[n-1]
	intervalMs := uint64(cur.DeltaMs)
	if intervalMs == 0 {
		intervalMs = tickDeltaMs
	}

	// --- Feature 0: RSSI normalized = (rssi + 30) / 70 ---
	f[0] = normalizeRSSI(int32(cur.RSSI))

	// --- Feature 1: RSSI delta ---
	if n >= 2 {
		prev := &ring[n-2]
		delta := int32(cur.RSSI) - int32(prev.RSSI)
		// Normalize: delta / 30, clamped to [-256, 256]
		f[1] = clampQ8(delta * q8one / 30)
	} else {
		f[1] = 0 // no delta, centered at 0
	}

	// --- Feature 2: RSSI EWM (α=0.3) ---
	if n >= 4 {
		ewm := int32(ring[0].RSSI) * q8one // seed in Q16.8 (raw dBm * 256)
		for i := 1; i < n; i++ {
			x := int32(ring[i].RSSI) * q8one
			ewm = (int32(ewmAlpha)*x + int32(ewmOneMinusAlpha)*ewm) >> 8
		}
		// ewm is now in Q8.8 representing a dBm value; normalize it
		f[2] = normalizeRSSI(ewm / q8one)
	} else {
		f[2] = q8half
	}

	// --- Feature 3: RSSI variance (over last 8 samples) ---
	if n >= varianceWindow {
		f[3] = computeRSSIVariance(ring[n-varianceWindow:])
	} else if n >= 2 {
		f[3] = computeRSSIVariance(ring)
	} else {
		f[3] = q8half
	}

	// --- Features 4, 5: TX retry ratio, TX fail ratio ---
	if n >= 2 {
		prev := &ring[n-2]
		dPkts := deltaU32(prev.TXPackets, cur.TXPackets)
		if dPkts > 10 {
			dRetries := deltaU32(prev.TXRetries, cur.TXRetries)
			dFailed := deltaU32(prev.TXFailed, cur.TXFailed)
			// ratio = delta / dPkts as Q8.8
			f[4] = ratioQ8(uint64(dRetries), uint64(dPkts))
			f[5] = ratioQ8(uint64(dFailed), uint64(dPkts))
		} else {
			f[4] = q8half
			f[5] = q8half
		}
	} else {
		f[4] = q8half
		f[5] = q8half
	}

	// --- Feature 6: RX retry ratio (not available) ---
	f[6] = 0

	// --- Feature 7: TX bitrate normalized ---
	f[7] = normalizeBitrate(uint32(cur.TXRateKbps))

	// --- Feature 8: TX bitrate delta ---
	if n >= 2 {
		prev := &ring[n-2]
		delta := int32(cur.TXRateKbps) - int32(prev.TXRateKbps)
		f[8] = clampQ8(delta * q8one / maxTXRate100Kbps)
	} else {
		f[8] = 0
	}

	// --- Feature 9: RX bitrate normalized ---
	f[9] = normalizeBitrate(uint32(cur.RXRateKbps))

	// --- Feature 10: Inactive ms normalized ---
	// inactive / 10000, clamped to [0, 256]. Cap the input at 10000 to
	// prevent int32 overflow on large InactiveMs values.
	inactiveMs := cur.InactiveMs
	if inactiveMs > 10000 {
		inactiveMs = 10000
	}
	f[10] = clampQ8Positive(int32(inactiveMs) * q8one / 10000)

	// --- Features 11, 12: TX/RX byte rate ---
	if n >= 2 {
		prev := &ring[n-2]
		// Rate in bytes per 2 s, normalized to 1 GB/s = 1e9 B/s.
		// Q8.8 value = (deltaBytes / tickDeltaMs) * 256 / 1_000_000
		// Rearranged: deltaBytes * 256 / (tickDeltaMs * 1_000_000)
		// = deltaBytes / (tickDeltaMs * 1_000_000 / 256)
		// = deltaBytes / 7812500 (integer divisor, avoids overflow)
		dTX := deltaBytes(prev.TXBytes, cur.TXBytes, prev.TXBytesBits, cur.TXBytesBits)
		dRX := deltaBytes(prev.RXBytes, cur.RXBytes, prev.RXBytesBits, cur.RXBytesBits)
		byteDivisor := intervalMs * 1000000 / q8one
		f[11] = saturatingQuotient(dTX, byteDivisor)
		f[12] = saturatingQuotient(dRX, byteDivisor)
	} else {
		f[11] = q8half
		f[12] = q8half
	}

	// --- Features 13, 14: TX/RX duration fraction ---
	if n >= 2 {
		prev := &ring[n-2]
		// fraction = ΔdurationUs / (tickDeltaMs * 1000)
		// In Q8.8: fraction * 256 = ΔdurationUs * 256 / (tickDeltaMs * 1000)
		dTXDur := deltaU64(prev.TXDurationUs, cur.TXDurationUs)
		dRXDur := deltaU64(prev.RXDurationUs, cur.RXDurationUs)
		durDivisor := intervalMs * 1000 / q8one
		if durDivisor > 0 {
			f[13] = saturatingQuotient(dTXDur, durDivisor)
			f[14] = saturatingQuotient(dRXDur, durDivisor)
		}
	} else {
		f[13] = q8half
		f[14] = q8half
	}

	// --- Feature 15: Survey noise normalized ---
	// (noise + 60) / 50, clamped [-256, 256]. Realistic noise (−90 to −100)
	// is negative after this transform.
	if cur.NoiseDBm == 0 {
		f[15] = q8half // no survey measurement
		f[16] = q8half
		return f
	}
	f[15] = clampQ8((int32(cur.NoiseDBm) + 60) * q8one / 50)

	// --- Feature 16: Channel busy fraction ---
	// BusyPct is 0–255 representing 0–100%. Map to Q8.8 [0, 256].
	f[16] = int16(int32(cur.BusyPct) * q8one / 255)

	return f
}

// --- helpers ---

// normalizeRSSI maps a dBm value to Q8.8: (rssi + 30) / 70, clamped to [-256, 256].
// The range spans roughly [−1, 1]; realistic RSSI (−30 to −90 dBm) produces
// negative values, so symmetric clamping is required.
func normalizeRSSI(rssi int32) int16 {
	v := (rssi + 30) * q8one / 70
	return clampQ8(v)
}

// normalizeBitrate maps a rate (in 100 kbps) to Q8.8: rate / 24010.
func normalizeBitrate(rate uint32) int16 {
	v := int32(rate) * q8one / maxTXRate100Kbps
	return clampQ8Positive(v)
}

// clampQ8 clamps a Q8.8 value to [-256, 256].
func clampQ8(v int32) int16 {
	if v < -q8one {
		return -q8one
	}
	if v > q8one {
		return int16(q8one)
	}
	return int16(v)
}

// clampQ8Positive clamps a Q8.8 value to [0, 256].
func clampQ8Positive(v int32) int16 {
	if v < 0 {
		return 0
	}
	if v > q8one {
		return int16(q8one)
	}
	return int16(v)
}

// ratioQ8 saturates before multiplication so valid cumulative counters cannot
// wrap a narrow intermediate and turn severe load into a healthy-looking zero.
func ratioQ8(numerator, denominator uint64) int16 {
	if denominator == 0 || numerator >= denominator {
		return q8one
	}
	return int16(numerator * q8one / denominator)
}

func saturatingQuotient(numerator, denominator uint64) int16 {
	if denominator == 0 || numerator >= denominator*q8one {
		return q8one
	}
	return int16(numerator / denominator)
}

// deltaU32 computes the forward delta of a cumulative uint32 counter,
// handling wraps (backward > 2^31) and resets (other backward → 0).
func deltaU32(prev, cur uint32) uint32 {
	if cur >= prev {
		return cur - prev
	}
	// Backward step: wrap if gap > 2^31, else reset.
	gap := prev - cur
	if gap > (1 << 31) {
		// Wrap: compute modulo 2^32 delta.
		return cur + (^prev + 1) // equivalent to cur - prev in uint32
	}
	return 0 // reset
}

// deltaU64 computes the forward delta of a cumulative uint64 counter.
// A backward step is treated as a reset (yields 0).
func deltaU64(prev, cur uint64) uint64 {
	if cur >= prev {
		return cur - prev
	}
	return 0
}

// deltaBytes respects the width reported by NL80211. Some QSDK station
// replies provide only 32-bit byte counters; a rollover at 4 GiB is a valid
// forward delta, while a small backward step is a reassociation reset. A
// width change is also a reset. The 2^31 ambiguity threshold corresponds to
// 8.59 Gbit/s over the daemon's usual two-second sampling interval.
func deltaBytes(prev, cur uint64, prevBits, curBits uint8) uint64 {
	if prevBits != curBits {
		return 0
	}
	if curBits != 32 {
		return deltaU64(prev, cur)
	}
	if prev > 0xffffffff || cur > 0xffffffff {
		return 0
	}
	if cur >= prev {
		return cur - prev
	}
	if prev-cur > 1<<31 {
		return (1<<32 - prev) + cur
	}
	return 0
}

// computeRSSIVariance computes variance of raw RSSI (dBm) values over the
// given slice, then normalizes to Q8.8: var_raw / 49 * 256.
// 49 ≈ 70² × 0.01 (the plan's /0.01 on normalized RSSI).
func computeRSSIVariance(obs []Observation) int16 {
	n := int32(len(obs))
	if n < 2 {
		return q8half
	}

	var sumX, sumX2 int32
	for i := range obs {
		x := int32(obs[i].RSSI)
		sumX += x
		sumX2 += x * x
	}

	// variance = (n*sumX2 - sumX*sumX) / (n*n)
	// Using population variance (the whole window is the population).
	num := n*sumX2 - sumX*sumX
	denom := n * n

	// Normalize: variance_raw / 49, then to Q8.8 (× 256)
	// = num * 256 / (denom * 49)
	v := num * q8one / (denom * 49)
	return clampQ8Positive(v)
}
