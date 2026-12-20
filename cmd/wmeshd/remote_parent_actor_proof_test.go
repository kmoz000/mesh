package main

import (
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type fakeParentQueryBuilder struct {
	next  byte
	calls int
}

func (f *fakeParentQueryBuilder) BuildParentProofQuery(_ wmproto.NodeID,
	_, _ [6]byte, dst []byte, _ time.Time) (wmproto.ExchangeID, int, error) {
	f.calls++
	f.next++
	dst[0], dst[1] = 0xa5, f.next
	return wmproto.ExchangeID{f.next}, 2, nil
}

func challengeActorFixture(t *testing.T) (*controllerPathActor, *fakePathControl,
	*challengedParentReadback, *fakeParentQueryBuilder, []controller.Node,
	trustedRootPathAPs, map[wmproto.NodeID]coord.AppliedParent, time.Time,
	*int, *[][]byte) {
	t.Helper()
	root, local, nodes, applied, localProof, now, policy := pathDecisionFixture()
	child, relay := nodes[1].ID, nodes[0].ID
	station := [6]byte{2, 6, 7, 8, 9, 10}
	queries := &fakeParentQueryBuilder{}
	sends, packets := new(int), new([][]byte)
	proof := newChallengedParentReadback(root, localProof, queries,
		func(parent wmproto.NodeID, packet []byte) error {
			if parent != relay {
				t.Fatalf("challenge sent to %x, want relay %x", parent, relay)
			}
			*sends++
			*packets = append(*packets, append([]byte(nil), packet...))
			if *sends == 1 {
				return errors.New("simulated lost first Query")
			}
			return nil
		}, map[wmproto.NodeID][6]byte{child: station})
	if proof == nil {
		t.Fatal("challenge adapter unavailable")
	}
	control := &fakePathControl{}
	actor := newControllerPathActor(root, control, proof, policy)
	if actor == nil {
		t.Fatal("actor unavailable")
	}
	return actor, control, proof, queries, nodes, local, applied, now, sends, packets
}

func TestRuntimeRemoteProofRequiresExactBindingAndInstallsChallenge(t *testing.T) {
	root, local, nodes, _, localProof, now, policy := pathDecisionFixture()
	actor := newControllerPathActor(root, &fakePathControl{}, localProof, policy)
	if err := enableChallengedParentProof(actor, &fakeParentQueryBuilder{},
		func(wmproto.NodeID, []byte) error { return nil }, nil); err == nil || actor.proof != localProof {
		t.Fatal("missing station binding changed actor proof")
	}
	child, remote := nodes[1].ID, nodes[0].ID
	station := [6]byte{2, 6, 7, 8, 9, 10}
	if err := enableChallengedParentProof(actor, &fakeParentQueryBuilder{},
		func(wmproto.NodeID, []byte) error { return nil },
		map[wmproto.NodeID][6]byte{child: station}); err != nil {
		t.Fatal(err)
	}
	if err := enableChallengedParentProof(actor, &fakeParentQueryBuilder{},
		func(wmproto.NodeID, []byte) error { return nil },
		map[wmproto.NodeID][6]byte{child: station}); err == nil {
		t.Fatal("nested remote proof adapter accepted")
	}
	proof, ok := actor.proof.(postOutcomeParentProof)
	if !ok {
		t.Fatal("actor did not receive challenged readback")
	}
	proof.RefreshParents(nodes, now)
	if !proof.CanObserve(child, remote, nodes[0].PathTelemetry.APBSS[0].BSSID) ||
		proof.CanObserve(child, remote, local.APBSS[0].BSSID) {
		t.Fatal("remote proof ignored exact parent AP ownership")
	}
}

func TestActorRemoteRollbackNeedsFreshChallengedParentReport(t *testing.T) {
	a, control, proof, queries, nodes, local, applied, now, sends, packets := challengeActorFixture(t)
	child, parent := nodes[1].ID, nodes[0].ID
	oldBSSID := nodes[0].PathTelemetry.APBSS[0].BSSID
	if status := a.Tick(local, nodes, applied, now); status != coord.ScheduleReady || !control.active {
		t.Fatalf("trial not armed: %s", status)
	}
	terminal := now.Add(2 * time.Second)
	control.trial.Outcome = wmproto.PathOutcome{ID: 1, Status: wmproto.PathOutcomeRolledBack,
		ObservedBSSID: oldBSSID}
	control.trial.OutcomeAt = terminal
	if status := a.Tick(local, nodes, applied, terminal); status != coord.SchedulePending || *sends != 0 {
		t.Fatalf("pre-terminal challenge issued: %s sends=%d", status, *sends)
	}
	nodes[0].LastReport = terminal.Add(100 * time.Millisecond)
	nodes[0].Sequence++
	issued := terminal.Add(100 * time.Millisecond)
	if status := a.Tick(local, nodes, applied, issued); status != coord.SchedulePending ||
		*sends != 1 || queries.calls != 1 || a.remoteChallenge == nil || !control.active {
		t.Fatalf("challenge not retained after lost Query: %s sends=%d calls=%d", status, *sends, queries.calls)
	}
	challenge := *a.remoteChallenge
	if challenge.child != child || challenge.parent != parent || challenge.bssid != oldBSSID ||
		!challenge.issuedAt.After(control.trial.OutcomeAt) {
		t.Fatalf("wrong challenge binding: %+v", challenge)
	}
	// A replay of a pre-challenge Report cannot reconcile the trial, even if
	// it claims the exact challenge bytes.
	nodes[0].PathTelemetry.ParentProof = pathtelemetry.ParentProof{Present: true,
		Challenge: challenge.challenge, BSSID: oldBSSID, StationMAC: challenge.station, AgeMS: 10}
	nodes[0].Sequence = challenge.parentSeq
	if status := a.Tick(local, nodes, applied, issued.Add(100*time.Millisecond)); status != coord.SchedulePending || control.resolved {
		t.Fatalf("reordered parent Report resolved: %s", status)
	}
	// The first retry uses the same authenticated Query exchange; it does not
	// create a second challenge or free the global command slot.
	nodes[0].PathTelemetry.ParentProof = pathtelemetry.ParentProof{}
	if status := a.Tick(local, nodes, applied, issued.Add(1100*time.Millisecond)); status != coord.SchedulePending || *sends != 2 || queries.calls != 1 ||
		string((*packets)[0]) != string((*packets)[1]) || a.nextID != 2 {
		t.Fatalf("lost Query not retried exactly once: %s sends=%d calls=%d", status, *sends, queries.calls)
	}
	// A Report with a different exchange is not proof for this trial.
	nodes[0].Sequence++
	nodes[0].LastReport = issued.Add(1200 * time.Millisecond)
	nodes[0].PathTelemetry.ParentProof = pathtelemetry.ParentProof{Present: true,
		Challenge: wmproto.ExchangeID{99}, BSSID: oldBSSID, StationMAC: challenge.station, AgeMS: 10}
	if status := a.Tick(local, nodes, applied, nodes[0].LastReport); status != coord.SchedulePending || control.resolved {
		t.Fatalf("wrong challenged Report resolved: %s", status)
	}
	// A fresh owned-AP read causally bound to the exact Query resolves it.
	nodes[0].Sequence++
	nodes[0].LastReport = issued.Add(1400 * time.Millisecond)
	nodes[0].PathTelemetry.ParentProof.Challenge = challenge.challenge
	if status := a.Tick(local, nodes, applied, nodes[0].LastReport); status != coord.ScheduleReady ||
		!control.resolved || a.pending != nil || a.remoteChallenge != nil || proof.active != nil {
		t.Fatalf("fresh remote proof did not reconcile: %s actor=%+v", status, a)
	}
}

func TestActorRemoteProofTimeoutRetainsPendingAndRestartCannotArm(t *testing.T) {
	a, control, proof, _, nodes, local, applied, now, sends, _ := challengeActorFixture(t)
	if status := a.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatalf("trial not armed: %s", status)
	}
	terminal := now.Add(2 * time.Second)
	control.trial.Outcome = wmproto.PathOutcome{ID: 1, Status: wmproto.PathOutcomeRejected,
		ObservedBSSID: nodes[0].PathTelemetry.APBSS[0].BSSID}
	control.trial.OutcomeAt = terminal
	nodes[0].LastReport, nodes[0].Sequence = terminal.Add(time.Second), nodes[0].Sequence+1
	if status := a.Tick(local, nodes, applied, nodes[0].LastReport); status != coord.SchedulePending || *sends != 1 {
		t.Fatalf("challenge not issued: %s sends=%d", status, *sends)
	}
	for _, step := range []time.Duration{2 * time.Second, 3 * time.Second, 8 * time.Second} {
		status := a.Tick(local, nodes, applied, terminal.Add(step))
		if step < 8*time.Second && status != coord.SchedulePending {
			t.Fatalf("missing proof released pending at %s: %s", step, status)
		}
		if step == 8*time.Second && (status != coord.ScheduleReconcileRequired ||
			a.pending == nil || !control.active || control.resolved || *sends != 3) {
			t.Fatalf("timeout released trial: status=%s sends=%d", status, *sends)
		}
	}
	// A new actor instance cannot start a second trial against a retained
	// controller transaction, even though its own pending pointer is empty.
	restarted := newControllerPathActor(a.root, control, proof, a.policy)
	if status := restarted.Tick(local, nodes, applied, terminal.Add(8*time.Second)); status != coord.ScheduleReconcileRequired || restarted.pending != nil {
		t.Fatalf("actor restart double-issued: %s", status)
	}
}

func TestActorDoesNotIssueExpiredPostOutcomeChallenge(t *testing.T) {
	a, control, _, queries, nodes, local, applied, now, sends, _ := challengeActorFixture(t)
	if status := a.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatalf("trial not armed: %s", status)
	}
	terminal := now.Add(time.Second)
	control.trial.Outcome = wmproto.PathOutcome{ID: 1, Status: wmproto.PathOutcomeRolledBack,
		ObservedBSSID: nodes[0].PathTelemetry.APBSS[0].BSSID}
	control.trial.OutcomeAt = terminal
	late := terminal.Add(7 * time.Second)
	nodes[0].Sequence++
	nodes[0].LastReport = late
	if status := a.Tick(local, nodes, applied, late); status != coord.ScheduleReconcileRequired ||
		*sends != 0 || queries.calls != 0 || a.pending == nil || !control.active {
		t.Fatalf("expired challenge issued or slot freed: %s sends=%d calls=%d", status, *sends, queries.calls)
	}
}

func TestRemoteChallengeAdapterRejectsDuplicateParentAndSecondChild(t *testing.T) {
	a, _, proof, _, nodes, local, applied, now, _, _ := challengeActorFixture(t)
	if status := a.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatalf("trial not armed: %s", status)
	}
	terminal := now.Add(time.Second)
	proof.RefreshParents(nodes, terminal.Add(time.Second))
	first, started := proof.StartChallenge(nodes[1].ID, nodes[0].ID,
		nodes[0].PathTelemetry.APBSS[0].BSSID, terminal, terminal.Add(time.Second))
	if !started || first.challenge == (wmproto.ExchangeID{}) {
		t.Fatal("first child challenge rejected")
	}
	second := wmproto.NodeID{88}
	proof.bindings[second] = [6]byte{2, 6, 7, 8, 9, 11}
	if _, started := proof.StartChallenge(second, nodes[0].ID,
		nodes[0].PathTelemetry.APBSS[0].BSSID, terminal, terminal.Add(2*time.Second)); started {
		t.Fatal("second child superseded outstanding challenge")
	}
	proof.ClearChallenge(first)
	nodes = append(nodes, nodes[0])
	proof.RefreshParents(nodes, terminal.Add(2*time.Second))
	if proof.CanObserve(nodes[1].ID, nodes[0].ID, nodes[0].PathTelemetry.APBSS[0].BSSID) {
		t.Fatal("duplicate parent identity accepted")
	}
}

func TestRecheckAfterLostRemoteProofRequiresBothLiveEndpoints(t *testing.T) {
	a, control, proof, queries, nodes, local, applied, now, _, _ := challengeActorFixture(t)
	a.Tick(local, nodes, applied, now)
	child, parent := &nodes[1], &nodes[0]
	bssid := parent.PathTelemetry.APBSS[0].BSSID
	done := now.Add(time.Second)
	control.trial.Outcome = wmproto.PathOutcome{ID: 1, Status: wmproto.PathOutcomeRolledBack, ObservedBSSID: bssid}
	control.trial.OutcomeAt = done
	issued := done.Add(time.Millisecond)
	parent.LastReport = issued
	a.Tick(local, nodes, applied, issued)
	first := *a.remoteChallenge
	late := issued.Add(remoteProofWindow + time.Second)
	parent.LastReport, child.LastReport = late, late
	parent.Sequence++
	child.Sequence++
	child.PathTelemetry.DirectiveState.HighestAcceptedID = 1
	parent.PathTelemetry.NumParentStations = 1
	parent.PathTelemetry.ParentStations[0] = pathtelemetry.ParentStation{BSSID: bssid, StationMAC: proof.bindings[child.ID]}
	// Even a matching delayed proof cannot complete an expired exchange.
	parent.PathTelemetry.ParentProof = pathtelemetry.ParentProof{Present: true, BSSID: bssid, StationMAC: first.station, Challenge: first.challenge}
	child.Links[0].AgeMs = 4000
	if a.Tick(local, nodes, applied, late) != coord.ScheduleReconcileRequired || queries.calls != 1 {
		t.Fatal("stale child data renewed proof")
	}
	child.Links[0].AgeMs = 0
	if a.Tick(local, nodes, applied, late) != coord.SchedulePending || queries.calls != 2 ||
		a.nextID != 2 || a.remoteChallenge.challenge == first.challenge || !control.active {
		t.Fatal("fresh endpoints did not renew only the independent readback")
	}
	parent.LastReport = late.Add(100 * time.Millisecond)
	parent.Sequence++
	parent.PathTelemetry.ParentProof = pathtelemetry.ParentProof{Present: true, BSSID: bssid, StationMAC: first.station, Challenge: first.challenge}
	if a.Tick(local, nodes, applied, parent.LastReport) != coord.SchedulePending || control.resolved {
		t.Fatal("expired exchange confirmed a renewed proof")
	}
	parent.PathTelemetry.ParentProof.Challenge = a.remoteChallenge.challenge
	if a.Tick(local, nodes, applied, parent.LastReport) != coord.ScheduleReady || !control.resolved || proof.active != nil {
		t.Fatal("fresh independent readback failed after telemetry returned")
	}
}
