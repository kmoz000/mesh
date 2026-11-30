package calibration

import (
	"errors"
	"math"
	"sort"
)

// ApplicationBudget names the same completed application transaction in each
// window. A transport handshake alone does not complete such a transaction.
type ApplicationBudget struct {
	Kind       string  `json:"kind"`
	DeadlineMS float64 `json:"deadline_ms"`
}

func (b ApplicationBudget) valid() bool {
	switch b.Kind {
	case "tcp_echo", "udp_echo", "http", "https", "dns":
		return b.DeadlineMS > 0 && !math.IsNaN(b.DeadlineMS) && !math.IsInf(b.DeadlineMS, 0)
	}
	return false
}

type ApplicationWindow struct {
	ApplicationBudget
	Scheduled int `json:"scheduled"`
	// Each entry is elapsed time through the successful response, or null for
	// a timeout/failed transaction. Omitted slots are invalid evidence.
	ElapsedMS []*float64 `json:"elapsed_ms"`
}

type applicationCounts struct {
	OnTime                int `json:"on_time"`
	P95BeyondDeadlineRuns int `json:"p95_beyond_deadline_runs"`
	Scheduled             int `json:"scheduled"`
	TimeoutOrFailure      int `json:"timeout_or_failure"`
	Late                  int `json:"late"`
}

func (w *ApplicationWindow) measure(b ApplicationBudget) (*float64, applicationCounts, error) {
	var counts applicationCounts
	if w.ApplicationBudget != b || w.Scheduled <= 0 || w.Scheduled != len(w.ElapsedMS) {
		return nil, counts, errors.New("application transaction, deadline, or scheduled outcome count mismatch")
	}
	onTime := make([]float64, 0, w.Scheduled)
	counts.Scheduled = w.Scheduled
	for _, elapsed := range w.ElapsedMS {
		switch {
		case elapsed == nil:
			counts.TimeoutOrFailure++
		case *elapsed <= 0 || math.IsNaN(*elapsed) || math.IsInf(*elapsed, 0):
			return nil, counts, errors.New("invalid application latency")
		case *elapsed > b.DeadlineMS:
			counts.Late++
		default:
			onTime = append(onTime, *elapsed)
		}
	}
	counts.OnTime = len(onTime)
	// ceil(0.95*N), including timeouts in N. If the rank is past the
	// on-time responses, its latency is beyond the deadline (exact value unknown).
	rank := w.Scheduled - w.Scheduled/20
	if rank <= counts.OnTime {
		sort.Float64s(onTime)
		return &onTime[rank-1], counts, nil
	}
	counts.P95BeyondDeadlineRuns = 1
	return nil, counts, nil
}
