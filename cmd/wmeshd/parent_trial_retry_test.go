package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/wmproto"
)

func TestParentRollbackRetrySchedule(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	policy.HoldDown = 30 * time.Second
	a := newControllerPathActor(root, &fakePathControl{}, proof, policy)
	d, status := choosePathDirective(root, local, nodes, applied, proof, now, 1, policy, nil)
	if status != coord.ScheduleReady {
		t.Fatal(status)
	}
	checkWindow := func(periods int) {
		t.Helper()
		deadline := now.Add(time.Duration(periods) * policy.HoldDown)
		if a.parentTrialAllowed(d, deadline.Add(-time.Nanosecond)) || !a.parentTrialAllowed(d, deadline) {
			t.Fatalf("unexpected retry window for %d periods", periods)
		}
		now = deadline
	}
	a.recordParentOutcome(d, wmproto.PathOutcomeRejected, now)
	checkWindow(1)
	for _, periods := range []int{1, 2, 4, 8, 8} {
		a.recordParentOutcome(d, wmproto.PathOutcomeRolledBack, now)
		checkWindow(periods)
	}
	now = now.Add(8 * policy.HoldDown)
	a.recordParentOutcome(d, wmproto.PathOutcomeRolledBack, now)
	checkWindow(1)
	a.recordParentOutcome(d, wmproto.PathOutcomeApplied, now)
	if len(a.failedPaths) != 0 {
		t.Fatal("success retained a failed path")
	}
}

func TestParentRetryOnlyFiltersReconciledExactPath(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	policy.HoldDown = 30 * time.Second
	c := &fakePathControl{}
	a := newControllerPathActor(root, c, proof, policy)
	if status := a.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	d := *a.pending
	// Exercise root-side reconciliation for a returned station.
	a.root = d.Scheduled.From
	c.trial.Outcome = wmproto.PathOutcome{ID: d.Directive.ID, Status: wmproto.PathOutcomeRolledBack, ObservedBSSID: d.FromBSSID}
	c.trial.OutcomeAt = now.Add(time.Millisecond)
	at := now.Add(2 * time.Millisecond)
	if status := a.Tick(local, nodes, applied, at); status != coord.ScheduleReconcileRequired || len(a.failedPaths) != 0 {
		t.Fatal("stale station proof changed retry state", status)
	}
	proof.at = at
	a.proof = proof
	if status := a.Tick(local, nodes, applied, at); status != coord.ScheduleReady || !c.resolved {
		t.Fatal("failed to reconcile rollback", status)
	}
	a.root = root
	if status := a.Tick(local, nodes, applied, at); status == coord.ScheduleReady || c.active {
		t.Fatal("reissued the rolled-back transition", status)
	}
	for _, change := range []func(*pathIssueDecision){
		func(v *pathIssueDecision) { v.Node[0]++ },
		func(v *pathIssueDecision) { v.Boot[0]++ },
		func(v *pathIssueDecision) { v.FromBSSID[5]++ },
		func(v *pathIssueDecision) { v.Directive.TargetNode[0]++ },
		func(v *pathIssueDecision) { v.Directive.TargetBSSID[5]++ },
		func(v *pathIssueDecision) { v.Directive.Radio++ },
		func(v *pathIssueDecision) { v.Directive.FrequencyMHz++ },
	} {
		other := d
		change(&other)
		if !a.parentTrialAllowed(other, at) {
			t.Fatal("unrelated path inherited cooldown", other)
		}
	}
	nodes[1].Boot[0]++
	if status := a.Tick(local, nodes, applied, at); status != coord.ScheduleReady || !c.active {
		t.Fatal("new boot inherited old path cooldown", status)
	}
}
