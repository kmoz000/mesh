package predict

import "math/bits"

// V2 rates use a 32-bit octave encoding, bounded by the wire type rather
// than by a particular radio, channel width, stream count or MLO profile.
const V2InputSize = 27

// FeaturesV2 adds explicit presence channels to the 17 fixed-point values.
// Channels 17..21 indicate current TX/RX rate, current TX/RX duration and
// current survey availability. Channels 22..26 indicate TX packets/retries/
// failed and TX/RX byte-counter availability at both delta endpoints.
// Zero means unavailable; 256 means available.
type FeaturesV2 [V2InputSize]int16

// ObservationV2 uses raw nl80211 rates in 100 kbit/s units. Presence is
// explicit: a reported zero is different from an unavailable measurement.
// Generation changes on reassociation or counter epoch changes.
type ObservationV2 struct {
	Observation
	TXRate100Kbps uint32
	RXRate100Kbps uint32
	HasTXRate     bool
	HasRXRate     bool
	HasTXDuration bool
	HasRXDuration bool
	HasSurvey     bool
	HasTXPackets  bool
	HasTXRetries  bool
	HasTXFailed   bool
	HasTXBytes    bool
	HasRXBytes    bool
	Generation    uint64
}

// ExtractV2 is feature extraction for a future, separately trained model.
// It is intentionally not called by the production predictor or daemon.
func ExtractV2(ring []ObservationV2) FeaturesV2 {
	var out FeaturesV2
	if len(ring) == 0 {
		for i := 0; i < 17; i++ {
			out[i] = q8half
		}
		return out
	}
	// A new station generation or cumulative-counter reset starts a new
	// window, so stale pre-reassociation traffic cannot enter delta features.
	start := len(ring) - 1
	for start > 0 && !v2WindowBreak(ring[start-1], ring[start]) {
		start--
	}
	segment := ring[start:]
	legacy := make([]Observation, len(segment))
	for i, obs := range segment {
		legacy[i] = obs.Observation
		// The v1 extractor supplies only unchanged non-rate formulas.
		legacy[i].TXRateKbps = 0
		legacy[i].RXRateKbps = 0
	}
	v1 := ExtractV1(legacy)
	copy(out[:17], v1[:])
	cur := segment[len(segment)-1]
	out[6] = q8half // RX retry is unavailable on this telemetry path.
	if cur.HasTXRate {
		out[7] = v2Rate(cur.TXRate100Kbps)
		out[17] = q8one
	} else {
		out[7] = q8half
	}
	if cur.HasRXRate {
		out[9] = v2Rate(cur.RXRate100Kbps)
		out[18] = q8one
	} else {
		out[9] = q8half
	}
	if len(segment) >= 2 && cur.HasTXRate && segment[len(segment)-2].HasTXRate {
		delta := int64(cur.TXRate100Kbps) - int64(segment[len(segment)-2].TXRate100Kbps)
		out[8] = v2RateDelta(segment[len(segment)-2].TXRate100Kbps, cur.TXRate100Kbps, delta)
	} else {
		out[8] = q8half
	}
	if cur.HasTXDuration {
		out[19] = q8one
	} else {
		out[13] = q8half
	}
	if cur.HasRXDuration {
		out[20] = q8one
	} else {
		out[14] = q8half
	}
	if len(segment) < 2 || !segment[len(segment)-2].HasTXDuration {
		out[13] = q8half
	}
	if len(segment) < 2 || !segment[len(segment)-2].HasRXDuration {
		out[14] = q8half
	}
	if cur.HasSurvey {
		out[21] = q8one
	} else {
		out[15], out[16] = q8half, q8half
	}
	if len(segment) < 2 {
		out[4], out[5], out[11], out[12] = q8half, q8half, q8half, q8half
	} else {
		prev := segment[len(segment)-2]
		if cur.HasTXPackets && prev.HasTXPackets {
			out[22] = q8one
		}
		if cur.HasTXRetries && prev.HasTXRetries {
			out[23] = q8one
		}
		if cur.HasTXFailed && prev.HasTXFailed {
			out[24] = q8one
		}
		if cur.HasTXBytes && prev.HasTXBytes {
			out[25] = q8one
		}
		if cur.HasRXBytes && prev.HasRXBytes {
			out[26] = q8one
		}
		if !cur.HasTXPackets || !prev.HasTXPackets || !cur.HasTXRetries || !prev.HasTXRetries {
			out[4] = q8half
		}
		if !cur.HasTXPackets || !prev.HasTXPackets || !cur.HasTXFailed || !prev.HasTXFailed {
			out[5] = q8half
		}
		if !cur.HasTXBytes || !prev.HasTXBytes {
			out[11] = q8half
		}
		if !cur.HasRXBytes || !prev.HasRXBytes {
			out[12] = q8half
		}
	}
	return out
}

func v2Rate(rate uint32) int16 {
	// Encode log2(1+rate) across all 32 bits of the 100-kbit/s input.
	// The fractional octave is linearly interpolated with integer math.
	// This remains monotone through MaxUint32 and never wraps on overflow.
	x := uint64(rate) + 1
	octave := bits.Len64(x) - 1
	base := uint64(1) << octave
	fraction := (x - base) * q8one / base
	return int16((uint64(octave)*q8one + fraction) / 32)
}

func v2RateDelta(previous, current uint32, delta int64) int16 {
	// Relative movement retains the same meaning across radio capabilities.
	// The maximum observed endpoint is always positive for nonzero delta.
	scale := previous
	if current > scale {
		scale = current
	}
	if scale == 0 {
		return 0
	}
	return int16(delta * q8one / int64(scale))
}

func v2WindowBreak(prev, cur ObservationV2) bool {
	if prev.Generation != cur.Generation {
		return true
	}
	if (prev.HasTXBytes && cur.HasTXBytes && prev.TXBytesBits != cur.TXBytesBits) || (prev.HasRXBytes && cur.HasRXBytes && prev.RXBytesBits != cur.RXBytesBits) {
		return true
	}
	if prev.HasTXPackets && cur.HasTXPackets && cur.TXPackets < prev.TXPackets && prev.TXPackets-cur.TXPackets <= 1<<31 {
		return true
	}
	if prev.HasTXRetries && cur.HasTXRetries && cur.TXRetries < prev.TXRetries && prev.TXRetries-cur.TXRetries <= 1<<31 {
		return true
	}
	if prev.HasTXFailed && cur.HasTXFailed && cur.TXFailed < prev.TXFailed && prev.TXFailed-cur.TXFailed <= 1<<31 {
		return true
	}
	if prev.HasTXBytes && cur.HasTXBytes && cur.TXBytes < prev.TXBytes && deltaBytes(prev.TXBytes, cur.TXBytes, prev.TXBytesBits, cur.TXBytesBits) == 0 {
		return true
	}
	if prev.HasRXBytes && cur.HasRXBytes && cur.RXBytes < prev.RXBytes && deltaBytes(prev.RXBytes, cur.RXBytes, prev.RXBytesBits, cur.RXBytesBits) == 0 {
		return true
	}
	if prev.HasTXDuration && cur.HasTXDuration && cur.TXDurationUs < prev.TXDurationUs {
		return true
	}
	if prev.HasRXDuration && cur.HasRXDuration && cur.RXDurationUs < prev.RXDurationUs {
		return true
	}
	return false
}
