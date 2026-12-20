package backhaul

import (
	"context"
	"crypto/rand"
	"net"
	"sync"
	"time"
)

const parentActionLimit = 64

// ParentActionJournal observes this process's parent-trial operation calls.
// The process cannot establish coverage for external firmware, managers or
// its detached rollback guard. Reports therefore never authorize a label.
type ParentActionJournal struct {
	mu      sync.Mutex
	clock   func() (time.Duration, error)
	report  ParentActionReport
	changed chan struct{}
}

type ParentActionReport struct {
	ClockResolutionMS int64               `json:"clock_resolution_ms"`
	FirstSequence     uint64              `json:"first_sequence,omitempty"`
	Origin            string              `json:"origin"`
	Version           uint8               `json:"version"`
	BootID            string              `json:"boot_id"`
	Epoch             string              `json:"process_epoch"`
	Scope             string              `json:"scope"`
	Complete          bool                `json:"complete"`
	ExternalOwners    string              `json:"external_owners"`
	StartMS           int64               `json:"coverage_start_uptime_ms"`
	EndMS             int64               `json:"coverage_end_uptime_ms"`
	ClockValid        bool                `json:"coverage_clock_valid"`
	ClockGaps         uint64              `json:"clock_gaps"`
	DroppedThrough    uint64              `json:"discarded_through_sequence"`
	LastSequence      uint64              `json:"last_sequence"`
	InFlight          int                 `json:"calls_in_progress"`
	Events            []ParentActionEvent `json:"events"`
}

type ParentActionEvent struct {
	Sequence  uint64 `json:"sequence"`
	Call      uint64 `json:"call_sequence"`
	AtMS      int64  `json:"at_uptime_ms"`
	Trial     uint64 `json:"trial_id"`
	Radio     uint8  `json:"radio"`
	Interface string `json:"interface"`
	BSSID     string `json:"bssid"`
	Action    string `json:"action"`
	Phase     string `json:"phase"`
}

func NewParentActionJournal(boot string, clock func() (time.Duration, error)) *ParentActionJournal {
	j := &ParentActionJournal{
		clock: clock, changed: make(chan struct{}, 1),
		report: ParentActionReport{Origin: "cameshd_agent_action_journal", Version: 1, BootID: boot, ClockResolutionMS: 10,
			Epoch: rand.Text(), Scope: "in_process_parent_trial_calls", ExternalOwners: "unobserved",
			Events: make([]ParentActionEvent, 0, parentActionLimit)},
	}
	j.advance()
	return j
}

func (j *ParentActionJournal) Epoch() string { return j.report.Epoch }

func (j *ParentActionJournal) Changes() <-chan struct{} { return j.changed }

// Called under mu after construction. Clock failure or regression breaks
// coverage. The next verified read starts a fresh interval and preserves the
// dropped sequence watermark; an old interval is never stretched over a gap.
func (j *ParentActionJournal) advance() bool {
	now, err := j.clock()
	at := now.Milliseconds()
	r := &j.report
	if err != nil || at < 0 || (r.ClockValid && at < r.EndMS) {
		if r.ClockValid || r.ClockGaps == 0 {
			r.ClockGaps++
		}
		r.ClockValid = false
		r.DroppedThrough = r.LastSequence
		r.Events = r.Events[:0]
		return false
	}
	if !r.ClockValid {
		r.StartMS = at
		r.ClockValid = true
	}
	r.EndMS = at
	return true
}

func (j *ParentActionJournal) record(event ParentActionEvent) uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	r := &j.report
	r.LastSequence++
	event.Sequence = r.LastSequence
	if event.Phase == "begin" {
		event.Call = event.Sequence
		r.InFlight++
	} else {
		r.InFlight--
	}
	if j.advance() {
		event.AtMS = r.EndMS
		if len(r.Events) == parentActionLimit {
			r.DroppedThrough = r.Events[0].Sequence
			copy(r.Events, r.Events[1:])
			r.Events = r.Events[:parentActionLimit-1]
			r.StartMS = r.Events[0].AtMS
		}
		r.Events = append(r.Events, event)
	}
	select {
	case j.changed <- struct{}{}:
	default:
	}
	return event.Call
}

func (j *ParentActionJournal) Snapshot() ParentActionReport {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.advance()
	result := j.report
	if len(result.Events) > 0 {
		result.FirstSequence = result.Events[0].Sequence
	}
	result.Events = append(make([]ParentActionEvent, 0, len(result.Events)), result.Events...)
	return result
}

type journaledParentOps struct {
	ParentTrialOps
	journal *ParentActionJournal
	id      uint64
	radio   uint8
	iface   string
}

func (j *ParentActionJournal) ObserveOps(ops ParentTrialOps, id uint64, radio uint8, iface string) ParentTrialOps {
	if j == nil {
		return ops
	}
	return &journaledParentOps{ops, j, id, radio, iface}
}

func (o *journaledParentOps) attempt(action string, a ParentAssociation, run func() error) error {
	event := ParentActionEvent{Trial: o.id, Radio: o.radio, Interface: o.iface,
		BSSID:  net.HardwareAddr(a.BSSID[:]).String(),
		Action: action, Phase: "begin"}
	event.Call = o.journal.record(event)
	err := run()
	event.Phase = "returned"
	if err != nil {
		event.Phase = "error"
	}
	o.journal.record(event)
	return err
}

func (o *journaledParentOps) Join(ctx context.Context, a ParentAssociation) error {
	return o.attempt("join", a, func() error { return o.ParentTrialOps.Join(ctx, a) })
}
func (o *journaledParentOps) Commit(ctx context.Context, a ParentAssociation) error {
	return o.attempt("commit", a, func() error { return o.ParentTrialOps.Commit(ctx, a) })
}
func (o *journaledParentOps) Restore(ctx context.Context, s ParentTrialSnapshot) error {
	return o.attempt("restore", s.Association, func() error { return o.ParentTrialOps.Restore(ctx, s) })
}
