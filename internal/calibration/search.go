package calibration

// Next probes are proposals for a separate measurement. Only paced offers can
// bound a pacing interval. An unpaced receiver rate can seed its first offer.
func nextProbe(s Search, l Limits, points []*Measured, runs int) Probe {
	stop := func(reason string) Probe { return Probe{Action: "stop", Reason: reason} }
	probe := func(action, reason string, offer uint64) Probe {
		return Probe{Action: action, Reason: reason, Profile: s.Profile, OfferedBPS: offer}
	}
	if runs >= s.MaxRuns {
		return stop("run_budget_exhausted")
	}
	inRange := map[uint64]*Measured{}
	var safe, unpaced *Measured
	for _, p := range points {
		if p.Profile != s.Profile || p.QdiscBPS != 0 {
			continue
		}
		if p.Unpaced {
			if p.Incomplete == 0 {
				unpaced = p
			}
			continue
		}
		n := *p.OfferedBPS
		if n < s.Min || n > s.Max {
			continue
		}
		inRange[n] = p
		if p.safe == p.Runs && p.safe >= l.Repeats && (safe == nil || n > *safe.OfferedBPS) {
			safe = p
		}
	}
	var low, high, pending uint64
	if safe != nil {
		low = *safe.OfferedBPS
	}
	for n, p := range inRange {
		if n > low && p.overBudget > 0 && (high == 0 || n < high) {
			high = n
		}
	}
	for n, p := range inRange {
		if n > low && (high == 0 || n < high) && p.safe == p.Runs && p.safe < l.Repeats && (pending == 0 || n < pending) {
			pending = n
		}
	}
	if pending > 0 {
		return probe("repeat", "confirm_service_budget", pending)
	}
	if safe != nil && low == s.Max {
		return stop("maximum_requested_offer_tested")
	}
	var next uint64
	reason := "initial_offer"
	switch {
	case high > 0:
		if safe == nil {
			if high == s.Min {
				return stop("minimum_offer_exceeded_service_budget")
			}
			low = s.Min
		}
		if high-low <= s.Resolution {
			if safe != nil {
				return stop("bracket_within_resolution")
			}
			next = low
		} else {
			next = low + (high-low)/2
		}
		reason = "narrow_observed_service_boundary"
	case safe != nil:
		// Stop spending runs if the higher qualified offer's best transfer
		// cannot match a lower offer's worst transfer under the same budget.
		for n, p := range inRange {
			if n < low && p.safe == p.Runs && p.safe >= l.Repeats && safe.MaxGoodput <= p.MinGoodput {
				return stop("higher_offer_delivered_no_gain")
			}
		}
		next = low + min(s.Max-low, max(s.Resolution, safe.MinGoodput))
		reason = "explore_above_confirmed_offer"
	default:
		next = s.Min
		if s.Start != nil {
			next = *s.Start
		}
		if unpaced != nil && unpaced.MinGoodput > 0 {
			next = max(s.Min, min(s.Max, unpaced.MinGoodput))
			reason = "seed_from_unpaced_receiver_rate"
		}
	}
	if inRange[next] != nil {
		return stop("existing_window_lacks_sufficient_evidence")
	}
	return probe("measure", reason, next)
}
