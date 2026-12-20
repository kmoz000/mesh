//go:build linux

package routefailover

import "time"

// Only primary monitoring may abbreviate a wired TCP dial. Eight successful
// observations span more than the six-sample intermittent-loss window.
type wiredProbeTiming struct {
	recent            [8]time.Duration
	next              int
	provisionalStreak int
}

func (w *wiredProbeTiming) budget(interval time.Duration) time.Duration {
	if w.recent[len(w.recent)-1] == 0 {
		return serviceDialTimeout
	}
	// Allow four times the slowest recent handshake and at least a quarter
	// of one monitoring interval for scheduling jitter.
	limit := interval / 4
	for _, rtt := range w.recent {
		limit = max(limit, 4*rtt)
	}
	return min(limit, serviceDialTimeout)
}

func (w *wiredProbeTiming) observe(r serviceDialResult, budget time.Duration, history *serviceProbeWindow) {
	if !r.ok && (w.provisionalStreak != 0 || (r.timeout && budget < serviceDialTimeout)) {
		// A shortened timeout starts a provisional streak. Subsequent
		// refusals or timeouts still count as consecutive misses, but cannot
		// promote the earlier deadline expirations into intermittent evidence.
		w.provisionalStreak++
		return
	}
	if w.provisionalStreak != 0 {
		// Unknown outcomes break the six-sample window. Relearn at full
		// budget; never count provisional misses as intermittent failures.
		*history = serviceProbeWindow{}
		*w = wiredProbeTiming{}
	}
	history.observe(r.ok)
	if !r.ok || r.handshake <= 0 || r.handshake > serviceDialTimeout {
		*w = wiredProbeTiming{}
		return
	}
	w.recent[w.next] = r.handshake
	w.next = (w.next + 1) % len(w.recent)
}
