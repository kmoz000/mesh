package coord

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

var scheduleEpoch = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

func schedulePolicy() SwitchSchedulePolicy {
	return SwitchSchedulePolicy{MaxAge: 3 * time.Second, HoldDown: 10 * time.Second, TrialTimeout: 5 * time.Second}
}

func applied(parent byte, at time.Time) AppliedParent {
	return AppliedParent{Parent: node(parent), SeenAt: at, Verified: true}
}

func TestNextParentSwitchUsesAppliedTreeNotProposedTree(t *testing.T) {
	now := scheduleEpoch
	// The proposed final tree 3->1, 4->3 has no cycle. In the applied tree,
	// however, 3 still points to 4. Moving 4 first would transiently loop.
	current := map[wmproto.NodeID]AppliedParent{
		node(2): applied(1, now), node(3): applied(4, now), node(4): applied(2, now),
	}
	move4 := ParentChoice{Node: node(4), Parent: node(3), Changed: true}
	candidates := []PathEdge{edge(4, 3, 1, now), edge(3, 1, 1, now)}
	if _, status := NextParentSwitch(node(1), now, now, []ParentChoice{move4}, candidates, current, nil, 10, schedulePolicy()); status != ScheduleNoEligibleProposal {
		t.Fatalf("descendant target accepted: %s", status)
	}
	move3 := ParentChoice{Node: node(3), Parent: node(1), Changed: true}
	first, status := NextParentSwitch(node(1), now, now, []ParentChoice{move4, move3}, candidates, current, nil, 10, schedulePolicy())
	if status != ScheduleReady || first.Node != node(3) || first.To != node(1) {
		t.Fatalf("first safe transaction=%+v, %s", first, status)
	}
	current[node(3)] = applied(1, now.Add(time.Second))
	second, status := NextParentSwitch(node(1), now.Add(time.Second), now.Add(time.Second),
		[]ParentChoice{move4}, candidates, current, nil, 11, schedulePolicy())
	if status != ScheduleReady || second.Node != node(4) || second.To != node(3) {
		t.Fatalf("second safe transaction=%+v, %s", second, status)
	}
}

func TestNextParentSwitchSerializesPendingAndLostOutcome(t *testing.T) {
	now := scheduleEpoch
	current := map[wmproto.NodeID]AppliedParent{
		node(2): applied(1, now), node(3): applied(1, now), node(4): applied(2, now),
	}
	choices := []ParentChoice{{Node: node(4), Parent: node(3), Changed: true}}
	candidates := []PathEdge{edge(4, 3, 1, now)}
	pending, status := NextParentSwitch(node(1), now, now, choices, candidates, current, nil, 7, schedulePolicy())
	if status != ScheduleReady || pending.ID != 7 || pending.From != node(2) || pending.To != node(3) {
		t.Fatalf("unexpected switch: %+v, %s", pending, status)
	}
	if _, status := NextParentSwitch(node(1), now.Add(time.Second), now.Add(time.Second), choices, candidates, current, &pending, 8, schedulePolicy()); status != SchedulePending {
		t.Fatalf("second switch during trial: %s", status)
	}
	if _, status := NextParentSwitch(node(1), pending.Deadline, pending.Deadline, choices, candidates, current, &pending, 8, schedulePolicy()); status != ScheduleReconcileRequired {
		t.Fatalf("timed-out switch auto retried: %s", status)
	}
	if ParentSwitchResolved(now.Add(time.Second), pending, ParentSwitchOutcome{}, current, schedulePolicy().MaxAge) {
		t.Fatal("lost outcome freed pending slot")
	}
	outcome := ParentSwitchOutcome{ID: 7, Node: node(4), ObservedParent: node(3), SeenAt: now.Add(time.Second), Verified: true}
	if ParentSwitchResolved(now.Add(time.Second), pending, outcome, current, schedulePolicy().MaxAge) {
		t.Fatal("outcome freed slot before applied state matched")
	}
	current[node(4)] = applied(3, now.Add(time.Second))
	if !ParentSwitchResolved(now.Add(time.Second), pending, outcome, current, schedulePolicy().MaxAge) {
		t.Fatal("confirmed applied target did not free slot")
	}
	rollback := ParentSwitchOutcome{ID: 7, Node: node(4), ObservedParent: node(2), SeenAt: now.Add(2 * time.Second), Verified: true}
	current[node(4)] = applied(2, now.Add(2*time.Second))
	if !ParentSwitchResolved(now.Add(2*time.Second), pending, rollback, current, schedulePolicy().MaxAge) {
		t.Fatal("verified rollback did not free slot")
	}
	rollback.ID++
	if ParentSwitchResolved(now.Add(2*time.Second), pending, rollback, current, schedulePolicy().MaxAge) {
		t.Fatal("wrong directive ID freed pending slot")
	}
}

func TestNextParentSwitchFlapHoldDownAndBrokenPath(t *testing.T) {
	now := scheduleEpoch
	current := map[wmproto.NodeID]AppliedParent{
		node(2): applied(1, now), node(3): applied(1, now),
		node(4): {Parent: node(2), SeenAt: now, SwitchedAt: now, Verified: true},
	}
	choice := []ParentChoice{{Node: node(4), Parent: node(3), Changed: true}}
	candidates := []PathEdge{edge(4, 3, 1, now)}
	if _, status := NextParentSwitch(node(1), now.Add(time.Second), now.Add(time.Second), choice, candidates, current, nil, 1, schedulePolicy()); status != ScheduleNoEligibleProposal {
		t.Fatalf("hold-down ignored during healthy flap: %s", status)
	}
	// A fresh observation of an unusable current association bypasses hold-down.
	cur := current[node(4)]
	cur.Verified = false
	cur.SeenAt = now.Add(time.Second)
	current[node(4)] = cur
	if _, status := NextParentSwitch(node(1), now.Add(time.Second), now.Add(time.Second), choice, candidates, current, nil, 1, schedulePolicy()); status != ScheduleReady {
		t.Fatalf("broken current path did not bypass hold-down: %s", status)
	}
	// If the alternate parent loses its path to root, no change is proposed.
	current[node(3)] = AppliedParent{Parent: node(1), SeenAt: now.Add(-4 * time.Second), Verified: true}
	if _, status := NextParentSwitch(node(1), now.Add(time.Second), now.Add(time.Second), choice, candidates, current, nil, 2, schedulePolicy()); status != ScheduleNoEligibleProposal {
		t.Fatalf("partitioned alternate accepted: %s", status)
	}
}

func TestNextParentSwitchRejectsStaleProposalAndAppliedCycles(t *testing.T) {
	now := scheduleEpoch.Add(10 * time.Second)
	current := map[wmproto.NodeID]AppliedParent{
		node(2): applied(1, now), node(3): applied(4, now), node(4): applied(3, now),
	}
	choice := []ParentChoice{{Node: node(2), Parent: node(3), Changed: true}}
	candidates := []PathEdge{edge(2, 3, 1, now)}
	if _, status := NextParentSwitch(node(1), now, now.Add(-4*time.Second), choice, candidates, current, nil, 1, schedulePolicy()); status != ScheduleStaleProposal {
		t.Fatalf("stale proposal accepted: %s", status)
	}
	if _, status := NextParentSwitch(node(1), now, now, choice, candidates, current, nil, 1, schedulePolicy()); status != ScheduleNoEligibleProposal {
		t.Fatalf("cyclic target chain accepted: %s", status)
	}
}

func TestNextParentSwitchRequiresFreshVerifiedCandidateEdge(t *testing.T) {
	now := scheduleEpoch.Add(10 * time.Second)
	current := map[wmproto.NodeID]AppliedParent{
		node(2): applied(1, now), node(3): applied(1, now), node(4): applied(2, now),
	}
	choice := []ParentChoice{{Node: node(4), Parent: node(3), Changed: true}}
	for _, tc := range []struct {
		name  string
		edges []PathEdge
		want  ScheduleStatus
	}{
		{"missing", nil, ScheduleNoEligibleProposal},
		{"stale", []PathEdge{edge(4, 3, 1, now.Add(-4*time.Second))}, ScheduleNoEligibleProposal},
		{"unverified", []PathEdge{{From: node(4), To: node(3), Cost: 1, SeenAt: now}}, ScheduleNoEligibleProposal},
		{"wrong parent", []PathEdge{edge(4, 2, 1, now)}, ScheduleNoEligibleProposal},
		{"fresh verified", []PathEdge{edge(4, 3, 1, now)}, ScheduleReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, status := NextParentSwitch(node(1), now, now, choice, tc.edges, current, nil, 1, schedulePolicy())
			if status != tc.want {
				t.Fatalf("got %s, want %s", status, tc.want)
			}
		})
	}
}

func TestNextParentSwitchRejectsConflictingDuplicateProposal(t *testing.T) {
	now := scheduleEpoch
	current := map[wmproto.NodeID]AppliedParent{
		node(2): applied(1, now), node(3): applied(1, now), node(4): applied(2, now),
	}
	choices := []ParentChoice{
		{Node: node(4), Parent: node(3), Changed: true},
		{Node: node(4), Parent: node(1), Changed: true},
	}
	edges := []PathEdge{edge(4, 3, 1, now), edge(4, 1, 1, now)}
	if _, status := NextParentSwitch(node(1), now, now, choices, edges, current, nil, 1, schedulePolicy()); status != ScheduleNoEligibleProposal {
		t.Fatalf("ambiguous duplicate node proposal accepted: %s", status)
	}
}

func TestParentSwitchResolvedRequiresPostIssueEvidence(t *testing.T) {
	issued := pathEpoch
	pending := PendingParentSwitch{ID: 3, Node: node(4), From: node(2), To: node(3),
		IssuedAt: issued, Deadline: issued.Add(5 * time.Second)}
	outcome := ParentSwitchOutcome{ID: 3, Node: node(4), ObservedParent: node(2),
		SeenAt: issued, Verified: true}
	applied := map[wmproto.NodeID]AppliedParent{
		node(4): {Parent: node(2), SeenAt: issued, Verified: true},
	}
	if ParentSwitchResolved(issued, pending, outcome, applied, 10*time.Second) {
		t.Fatal("pre-trial state and same-time outcome freed pending slot")
	}
	outcome.SeenAt = issued.Add(time.Millisecond)
	if ParentSwitchResolved(outcome.SeenAt, pending, outcome, applied, 10*time.Second) {
		t.Fatal("pre-trial applied observation freed pending slot")
	}
	applied[node(4)] = AppliedParent{Parent: node(2), SeenAt: issued.Add(time.Millisecond), Verified: true}
	if !ParentSwitchResolved(issued.Add(time.Millisecond), pending, outcome, applied, 10*time.Second) {
		t.Fatal("strictly post-issue matching evidence did not reconcile")
	}
}
