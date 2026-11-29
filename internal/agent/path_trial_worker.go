package agent

import (
	"sync"

	"wantasticmesh/internal/wmproto"
)

// PathTrialWorker runs an injected device transaction away from the packet
// loop. The runner must own its own independent rollback deadline; the worker
// is only a bounded admission and reporting layer.
type PathTrialWorker struct {
	mu     sync.Mutex
	run    func(wmproto.PathDirective) wmproto.PathOutcome
	state  PathTrialSnapshot
	lastID uint64
}

func NewPathTrialWorker(run func(wmproto.PathDirective) wmproto.PathOutcome) *PathTrialWorker {
	return &PathTrialWorker{run: run}
}

func (w *PathTrialWorker) Queue(d wmproto.PathDirective) bool {
	if w == nil || w.run == nil || d.ID == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state.Active || d.ID <= w.lastID {
		return false
	}
	w.lastID = d.ID
	w.state = PathTrialSnapshot{Outcome: wmproto.PathOutcome{ID: d.ID,
		Status: wmproto.PathOutcomeAccepted}, Active: true}
	go w.execute(d)
	return true
}

func (w *PathTrialWorker) execute(d wmproto.PathDirective) {
	o := w.run(d)
	// The runner cannot manufacture an Applied result for a different ID or
	// leave a transaction forever Accepted after it has returned.
	if o.ID != d.ID || !isTerminalPathOutcome(o) {
		o = wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
	}
	w.mu.Lock()
	w.state = PathTrialSnapshot{Outcome: o}
	w.mu.Unlock()
}

func (w *PathTrialWorker) Snapshot() PathTrialSnapshot {
	if w == nil {
		return PathTrialSnapshot{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}
