package agent

import (
	"sync"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// PathTrialWorker runs an injected device transaction away from the packet
// loop. The runner must own its own independent rollback deadline; the worker
// is only a bounded admission and reporting layer.
type PathTrialWorker struct {
	mu               sync.Mutex
	run              func(wmproto.PathDirective) wmproto.PathOutcome
	qualifiedRun     func(wmproto.PathDirective, [6]byte) wmproto.PathOutcome
	state            PathTrialSnapshot
	lastID           uint64
	resetAfterTrial  bool
	readiness        pathtelemetry.TrialReadiness
	readinessAt      time.Time
	requireReadiness bool
}

func NewPathTrialWorker(run func(wmproto.PathDirective) wmproto.PathOutcome) *PathTrialWorker {
	return &PathTrialWorker{run: run}
}

// NewQualifiedPathTrialWorker passes the exact current BSSID observed by the
// readiness worker to the device runner. The device must re-read and compare
// it before any association mutation.
func NewQualifiedPathTrialWorker(run func(wmproto.PathDirective, [6]byte) wmproto.PathOutcome) *PathTrialWorker {
	return &PathTrialWorker{qualifiedRun: run, requireReadiness: true}
}

func (w *PathTrialWorker) Queue(d wmproto.PathDirective) bool {
	if w == nil || w.run == nil && w.qualifiedRun == nil || d.ID == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state.Active || w.resetAfterTrial || d.ID <= w.lastID {
		return false
	}
	if w.requireReadiness && (!w.readiness.Present || time.Since(w.readinessAt) > 4*time.Second ||
		w.readiness.TargetBSSID != d.TargetBSSID || w.readiness.Radio != d.Radio ||
		w.readiness.FrequencyMHz != d.FrequencyMHz) {
		return false
	}
	w.lastID = d.ID
	current := w.readiness.CurrentBSSID
	w.state = PathTrialSnapshot{Outcome: wmproto.PathOutcome{ID: d.ID,
		Status: wmproto.PathOutcomeAccepted}, Active: true}
	go w.execute(d, current)
	return true
}

func (w *PathTrialWorker) execute(d wmproto.PathDirective, current [6]byte) {
	var o wmproto.PathOutcome
	if w.qualifiedRun != nil {
		o = w.qualifiedRun(d, current)
	} else {
		o = w.run(d)
	}
	// The runner cannot manufacture an Applied result for a different ID or
	// leave a transaction forever Accepted after it has returned.
	if o.ID != d.ID || !isTerminalPathOutcome(o) {
		o = wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
	}
	w.mu.Lock()
	if w.resetAfterTrial {
		// A new controller boot has a new directive ID namespace. Do not
		// publish the old controller's outcome into that namespace, and do
		// not accept its first command until this local trial has finished.
		w.state = PathTrialSnapshot{}
		w.lastID = 0
		w.resetAfterTrial = false
	} else {
		w.state = PathTrialSnapshot{Outcome: o}
	}
	w.mu.Unlock()
}

// ControllerEpochChanged invalidates the old controller's ID namespace. An
// active local trial is allowed to finish its own rollback deadline first.
func (w *PathTrialWorker) ControllerEpochChanged() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// A controller epoch changes the command namespace. Require a new local
	// eligibility proof before advertising or accepting another command.
	w.readiness = pathtelemetry.TrialReadiness{}
	w.readinessAt = time.Time{}
	if w.state.Active {
		w.resetAfterTrial = true
		return
	}
	w.state = PathTrialSnapshot{}
	w.lastID = 0
}

func (w *PathTrialWorker) Snapshot() PathTrialSnapshot {
	if w == nil {
		return PathTrialSnapshot{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.state
	if age := time.Since(w.readinessAt); !s.Active && w.readiness.Present && age >= 0 && age <= 4*time.Second {
		s.Readiness = w.readiness
		s.Readiness.SlowService = w.readiness.SlowService.Aged(age)
	}
	return s
}

// RequireReadiness makes a hardware worker reject even authenticated commands
// when its independent local eligibility cache is absent or stale.
func (w *PathTrialWorker) RequireReadiness() {
	w.mu.Lock()
	w.requireReadiness = true
	w.mu.Unlock()
}

// SetReadiness is called by a slow Linux readback worker, never by the packet
// loop. A zero value immediately retracts readiness.
func (w *PathTrialWorker) SetReadiness(r pathtelemetry.TrialReadiness) {
	w.mu.Lock()
	w.readiness = r
	w.readinessAt = time.Now()
	w.mu.Unlock()
}
