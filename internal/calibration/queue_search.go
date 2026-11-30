package calibration

// nextQueueProbe varies only the gross egress queue ceiling for unpaced
// traffic. A shortfall in receiver payload suggests testing a higher ceiling.
// A breach of latency, loss or retransmission limits bounds upward exploration.
func nextQueueProbe(s QueueSearch, l Limits, points []*Measured, runs int) Probe {
	stop := func(reason string) Probe { return Probe{Action: "stop", Reason: reason} }
	if runs >= s.MaxRuns {
		return stop("run_budget_exhausted")
	}
	var lower, upper uint64
	measured := make(map[uint64]*Measured)
	for _, p := range points {
		n := p.QdiscBPS
		if p.Profile != s.Profile || !p.Unpaced || n < s.Min || n > s.Max {
			continue
		}
		measured[n] = p
		if p.overBudget > 0 && (upper == 0 || n < upper) {
			upper = n
		}
	}
	var repeat uint64
	for n, p := range measured {
		if upper != 0 && n >= upper || p.safe != p.Runs {
			continue
		}
		if p.Pass == p.Runs && p.Runs < l.Repeats {
			if repeat == 0 || n < repeat {
				repeat = n
			}
		} else {
			lower = max(lower, n)
		}
	}
	if repeat != 0 {
		return Probe{Action: "repeat", Profile: s.Profile, QdiscBPS: repeat, Reason: "confirm_queue_service_budget"}
	}

	next, reason := s.Min, "initial_queue_ceiling"
	switch {
	case upper != 0:
		if upper == s.Min || (lower != 0 && upper-lower <= s.Resolution) {
			return stop("queue_boundary_within_resolution")
		}
		if lower != 0 || upper-s.Min > s.Resolution {
			lo := max(lower, s.Min)
			next = lo + (upper-lo)/2
		}
		reason = "narrow_queue_service_boundary"
	case lower != 0 && queueGoodputPlateau(measured, lower, l.Repeats):
		return stop("higher_queue_ceiling_delivered_no_gain")
	case lower == s.Max:
		return stop("maximum_requested_queue_ceiling_tested")
	case lower != 0:
		next = lower + min(s.Max-lower, s.Resolution)
		reason = "explore_higher_queue_ceiling"
	}
	if measured[next] != nil {
		return stop("existing_queue_window_lacks_sufficient_evidence")
	}
	return Probe{Action: "measure", Profile: s.Profile, QdiscBPS: next, Reason: reason}
}

// Require independent repeats at both ceilings. One unusually fast low run or
// one unusually slow high run is insufficient evidence to end the search.
func queueGoodputPlateau(points map[uint64]*Measured, highest uint64, repeats int) bool {
	high := points[highest]
	if high.safe != high.Runs || high.Runs < repeats {
		return false
	}
	for ceiling, low := range points {
		if ceiling < highest && low.safe == low.Runs && low.Runs >= repeats && low.MinGoodput >= high.MaxGoodput {
			return true
		}
	}
	return false
}
