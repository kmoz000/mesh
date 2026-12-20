package main

import (
	"time"

	"wantasticmesh/internal/wmproto"
)

// A rollback establishes a result for one directed transition in one child
// boot. Another AP on the same parent, or a different source, can still work.
type parentTrialPath struct {
	node, target wmproto.NodeID
	boot         wmproto.BootID
	from, to     [6]byte
	frequency    uint16
	radio        uint8
}

func attemptedParentPath(d pathIssueDecision) parentTrialPath {
	return parentTrialPath{node: d.Node, boot: d.Boot, target: d.Directive.TargetNode,
		from: d.FromBSSID, to: d.Directive.TargetBSSID, frequency: d.Directive.FrequencyMHz, radio: d.Directive.Radio}
}

type parentRetry struct {
	until, forgetAt time.Time
	periods         uint8
}

func (a *controllerPathActor) parentTrialAllowed(d pathIssueDecision, now time.Time) bool {
	if last := a.lastAttempt[d.Node]; a.policy.ExploreDegraded && a.policy.HoldDown > 0 &&
		!last.IsZero() && now.Sub(last) < a.policy.HoldDown {
		return false
	}
	return !now.Before(a.failedPaths[attemptedParentPath(d)].until)
}

// Update only after the controller independently reconciles the outcome.
// Repeated verified rollbacks back off for 1, 2, 4 and then 8 hold periods.
// A rejected preflight waits one period; it did not measure the target path.
func (a *controllerPathActor) recordParentOutcome(d pathIssueDecision, outcome wmproto.PathOutcomeStatus, now time.Time) {
	if a.policy.HoldDown <= 0 {
		return
	}
	for path, entry := range a.failedPaths {
		if !now.Before(entry.forgetAt) {
			delete(a.failedPaths, path)
		}
	}
	key := attemptedParentPath(d)
	if outcome == wmproto.PathOutcomeApplied {
		delete(a.failedPaths, key)
		return
	}
	if outcome != wmproto.PathOutcomeRejected && outcome != wmproto.PathOutcomeRolledBack {
		return
	}
	periods := uint8(1)
	if outcome == wmproto.PathOutcomeRolledBack {
		periods = max(periods, min(8, a.failedPaths[key].periods*2))
	}
	next := now
	for i := uint8(0); i < periods; i++ {
		next = next.Add(a.policy.HoldDown)
	}
	if a.failedPaths == nil {
		a.failedPaths = make(map[parentTrialPath]parentRetry)
	}
	// Retain the failure streak for one more equal interval after the path
	// becomes eligible again. An infrequent failure starts a new streak.
	if outcome == wmproto.PathOutcomeRejected {
		periods = 0
	}
	a.failedPaths[key] = parentRetry{until: next, forgetAt: next.Add(next.Sub(now)), periods: periods}
}
