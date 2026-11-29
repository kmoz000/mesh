package predict

// V2RateScale100Kbps is 8 Gbit/s in 100 kbit/s units. It covers the
// observed 6.38 Gbit/s T2 PHY without collapsing it to v1's 2.401 Gbit/s.
const V2RateScale100Kbps uint64 = 80000
const V2InputSize = 22

// FeaturesV2 adds explicit presence channels to the 17 fixed-point values.
// Channels 17..21 respectively indicate TX rate, RX rate, TX duration,
// RX duration, and survey availability (0 = absent, 256 = present).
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
		out[8] = v2RateDelta(delta)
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
	return out
}

func v2Rate(rate uint32) int16 {
	v := uint64(rate)
	if v >= V2RateScale100Kbps {
		return q8one
	}
	return int16(v * q8one / V2RateScale100Kbps)
}

func v2RateDelta(delta int64) int16 {
	if delta >= int64(V2RateScale100Kbps) {
		return q8one
	}
	if delta <= -int64(V2RateScale100Kbps) {
		return -q8one
	}
	return int16(delta * q8one / int64(V2RateScale100Kbps))
}

func v2WindowBreak(prev, cur ObservationV2) bool {
	if prev.Generation != cur.Generation {
		return true
	}
	if prev.TXBytesBits != cur.TXBytesBits || prev.RXBytesBits != cur.RXBytesBits {
		return true
	}
	if cur.TXPackets < prev.TXPackets && prev.TXPackets-cur.TXPackets <= 1<<31 {
		return true
	}
	if cur.TXRetries < prev.TXRetries && prev.TXRetries-cur.TXRetries <= 1<<31 {
		return true
	}
	if cur.TXFailed < prev.TXFailed && prev.TXFailed-cur.TXFailed <= 1<<31 {
		return true
	}
	if cur.TXBytes < prev.TXBytes && deltaBytes(prev.TXBytes, cur.TXBytes, prev.TXBytesBits, cur.TXBytesBits) == 0 {
		return true
	}
	if cur.RXBytes < prev.RXBytes && deltaBytes(prev.RXBytes, cur.RXBytes, prev.RXBytesBits, cur.RXBytesBits) == 0 {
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
