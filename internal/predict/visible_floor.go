package predict

// VisibleSeverityFloor is a lower bound justified by measurements still
// available while TX_FAILED is missing. signalValid means that every RSSI in
// this continuous window came from a successful signal read. Callers must not
// substitute a missing signal with zero or reuse an old association window.
func VisibleSeverityFloor(window []ObservationV2, signalValid bool) RuleResult {
	if len(window) < 2 || !V2WindowReady(window) {
		return RuleResult{}
	}
	cur, prev := window[len(window)-1], window[len(window)-2]
	c, p := cur.Observation, prev.Observation
	// A visible previous failure value and the masked current zero must never
	// form an artificial failure delta (including a counter wrap).
	c.TXFailed, p.TXFailed = 0, 0
	if !cur.HasTXPackets || !prev.HasTXPackets || !cur.HasTXRetries || !prev.HasTXRetries {
		c.TXPackets, p.TXPackets, c.TXRetries, p.TXRetries = 0, 0, 0, 0
	}
	if !cur.HasRXBytes || !prev.HasRXBytes {
		c.RXBytesBits, p.RXBytesBits = 0, 0
	}
	if !signalValid || c.RSSI >= 0 || p.RSSI >= 0 {
		// Zero is neutral for both RSSI rules. The caller must establish
		// signal presence on the whole window, not guess from stale values.
		c.RSSI, p.RSSI = 0, 0
	}
	var fastest uint32
	for _, sample := range window {
		if sample.HasTXRate && sample.TXRate100Kbps > fastest {
			fastest = sample.TXRate100Kbps
		}
	}
	r := CheckRulesWithTXRate(c, p, cur.TXRate100Kbps, cur.HasTXRate, fastest)
	// Defensive exclusion if the shared rule detector changes later.
	r.Triggered &^= RuleFailSpike
	r.Severity = SeverityHealthy
	if r.Triggered&(RuleRSSIDrop|RuleSilence) != 0 {
		r.Severity = SeverityFailing
	} else if r.Triggered != 0 {
		r.Severity = SeverityDegrading
	}
	return r
}
