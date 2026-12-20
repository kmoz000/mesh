package predict

// Rule bit positions in RuleResult.Triggered.
const (
	RuleRSSIDrop    = 1 << 0 // bit 0
	RuleRetrySpike  = 1 << 1 // bit 1
	RuleFailSpike   = 1 << 2 // bit 2
	RuleMCSCollapse = 1 << 3 // bit 3
	RuleSilence     = 1 << 4 // bit 4
	RuleWeakRSSI    = 1 << 5 // bit 5
)

// Severity levels.
const (
	SeverityHealthy   = 0
	SeverityDegrading = 1
	SeverityFailing   = 2
)

// Rule thresholds (from the design plan §4).
const (
	rssiDropThreshold   = 12   // dB drop between consecutive samples
	retryRatioThreshold = 400  // per 1000 packets (40%)
	failRatioThreshold  = 100  // per 1000 packets (10%)
	mcsCollapsePercent  = 25   // TX rate below 25% of max
	silenceThresholdMs  = 4000 // inactive ms threshold
	weakRSSIThreshold   = -75  // dBm, at or below
	minPacketsForRatio  = 10   // minimum ΔTxPackets for ratio rules
)

// RuleResult holds the output of the rule-based detector.
type RuleResult struct {
	Triggered uint8 // bitfield of triggered rules
	Severity  uint8 // 0=healthy, 1=degrading, 2=failing
}

// CheckRules runs the 6 deterministic rules on a pair of consecutive
// observations. maxTXRate is the maximum TX rate (in 100 kbps units)
// observed for this link over its lifetime; it is needed for the
// mcs_collapse rule. If maxTXRate is 0, the mcs_collapse rule is
// suppressed (insufficient history).
//
// Rule severity:
//   - rssi_drop:    failing  (RSSI fell more than 12 dB)
//   - retry_spike:  degrading (retry ratio > 40%)
//   - fail_spike:   failing  (fail ratio > 10%)
//   - mcs_collapse: degrading (TX rate < 25% of max)
//   - silence:      failing  (InactiveMs > 4000 without contradictory peer RX progress)
//   - weak_rssi:    degrading (RSSI ≤ −75 dBm)
//
// Note: rssi_drop checks previous.RSSI - current.RSSI > 12 (a drop
// means the current reading is lower than the previous one).
func CheckRules(current, previous Observation, maxTXRate uint16) RuleResult {
	return CheckRulesWithTXRate(current, previous, uint32(current.TXRateKbps), true, uint32(maxTXRate))
}

// CheckRulesWithTXRate uses the full nl80211 TX bitrate (100 kbps units) for
// the relative collapse rule. Presence is explicit: an unavailable rate must
// not be interpreted as a measured zero. Other V1 rules and features are
// identical to CheckRules.
func CheckRulesWithTXRate(current, previous Observation, txRate100Kbps uint32, hasTXRate bool, maxTXRate100Kbps uint32) RuleResult {
	var r RuleResult

	// Rule 0: rssi_drop — RSSI fell more than 12 dB.
	// A drop means previous RSSI was higher than current.
	if int32(previous.RSSI)-int32(current.RSSI) > rssiDropThreshold {
		r.Triggered |= RuleRSSIDrop
		r.Severity = escalate(r.Severity, SeverityFailing)
	}

	// Compute packet deltas for ratio rules.
	dPkts := deltaU32(previous.TXPackets, current.TXPackets)

	if dPkts >= minPacketsForRatio {
		dRetries := deltaU32(previous.TXRetries, current.TXRetries)
		dFailed := deltaU32(previous.TXFailed, current.TXFailed)

		// Rule 1: retry_spike — retry ratio > 400 per 1000.
		if uint64(dRetries)*1000/uint64(dPkts) > retryRatioThreshold {
			r.Triggered |= RuleRetrySpike
			r.Severity = escalate(r.Severity, SeverityDegrading)
		}

		// Rule 2: fail_spike — fail ratio > 100 per 1000.
		if uint64(dFailed)*1000/uint64(dPkts) > failRatioThreshold {
			r.Triggered |= RuleFailSpike
			r.Severity = escalate(r.Severity, SeverityFailing)
		}
	}

	// Rule 3: mcs_collapse — TX rate < 25% of max observed.
	if hasTXRate && maxTXRate100Kbps > 0 {
		// Widen before multiplying so even a maximum near MaxUint32 cannot
		// overflow. Integer truncation preserves the old threshold for
		// every rate representable in the V1 observation.
		threshold := uint64(maxTXRate100Kbps) * mcsCollapsePercent / 100
		if uint64(txRate100Kbps) < threshold {
			r.Triggered |= RuleMCSCollapse
			r.Severity = escalate(r.Severity, SeverityDegrading)
		}
	}

	// Rule 4: silence — InactiveMs > 4000.
	// Some AP drivers leave inactive time high while receiving from this
	// peer. Progress between two fresh reads contradicts a longer silence.
	// Require matching, present counter widths and a strictly increasing
	// value so a reset or newly available counter cannot clear the rule.
	if current.InactiveMs > silenceThresholdMs && !current.ReceivedSince(previous, silenceThresholdMs) {
		r.Triggered |= RuleSilence
		r.Severity = escalate(r.Severity, SeverityFailing)
	}

	// Rule 5: weak_rssi — RSSI ≤ −75 dBm.
	if int32(current.RSSI) <= weakRSSIThreshold {
		r.Triggered |= RuleWeakRSSI
		r.Severity = escalate(r.Severity, SeverityDegrading)
	}

	return r
}

// escalate returns the higher of the two severity levels.
func escalate(current, proposed uint8) uint8 {
	if proposed > current {
		return proposed
	}
	return current
}

// ReceivedSince reports fresh, same-width peer RX progress inside a measured
// time interval. It never infers reception from a reset, wrap or missing counter.
func (current Observation) ReceivedSince(previous Observation, maxElapsedMS uint32) bool {
	return current.DeltaMs > 0 && current.DeltaMs <= maxElapsedMS &&
		(current.RXBytesBits == 32 || current.RXBytesBits == 64) &&
		current.RXBytesBits == previous.RXBytesBits && current.RXBytes > previous.RXBytes
}
