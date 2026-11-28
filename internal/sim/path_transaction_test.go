package sim

import (
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/wmproto"
)

var pathTxnEpoch = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

func pathTxnID(b byte) wmproto.NodeID { return wmproto.NodeID{b} }

func pathTxnEdge(from, to byte, cost uint32, at time.Time) coord.PathEdge {
	return coord.PathEdge{From: pathTxnID(from), To: pathTxnID(to), Cost: cost, SeenAt: at, Verified: true}
}

func pathTxnFixture(t *testing.T) (*PathTransactionSim, []coord.PathEdge) {
	t.Helper()
	now := pathTxnEpoch
	cfg := PathTransactionConfig{
		Root: pathTxnID(1), Node: pathTxnID(4), CurrentParent: pathTxnID(2), Now: now,
		Policy: coord.SwitchSchedulePolicy{MaxAge: 10 * time.Second, TrialTimeout: 5 * time.Second},
		Applied: map[wmproto.NodeID]coord.AppliedParent{
			pathTxnID(2): {Parent: pathTxnID(1), SeenAt: now, Verified: true},
			pathTxnID(3): {Parent: pathTxnID(1), SeenAt: now, Verified: true},
			pathTxnID(4): {Parent: pathTxnID(2), SeenAt: now, Verified: true},
		},
		BSS: map[wmproto.NodeID]PathSimBSS{
			pathTxnID(2): {BSSID: [6]byte{2, 3, 4, 5, 6, 2}, Radio: 2, FrequencyMHz: 6595},
			pathTxnID(3): {BSSID: [6]byte{2, 3, 4, 5, 6, 3}, Radio: 2, FrequencyMHz: 6595},
		},
	}
	s, err := NewPathTransactionSim(cfg)
	if err != nil {
		t.Fatal(err)
	}
	edges := []coord.PathEdge{
		pathTxnEdge(2, 1, 10, now), pathTxnEdge(3, 1, 5, now),
		pathTxnEdge(4, 2, 4, now), pathTxnEdge(4, 3, 2, now),
	}
	return s, edges
}

func TestPathTransactionAuthenticatedSuccessWithReorderedEvidence(t *testing.T) {
	for _, outcomeFirst := range []bool{false, true} {
		s, edges := pathTxnFixture(t)
		if status := s.Propose(edges); status != coord.ScheduleReady {
			t.Fatalf("proposal status=%s", status)
		}
		ack, err := s.IssueAck()
		if err != nil || s.DeliverAck(ack) != nil {
			t.Fatalf("deliver ack: %v", err)
		}
		if err := s.DeliverAck(ack); err != wmproto.ErrReplay {
			t.Fatalf("duplicate Ack accepted: %v", err)
		}
		if err := s.Advance(pathTxnEpoch.Add(100 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if err := s.Associate(); err != nil {
			t.Fatal(err)
		}
		if s.LocalParent != pathTxnID(3) {
			t.Fatal("virtual STA did not reach target")
		}
		if err := s.VerifyForwarding(true); err != nil {
			t.Fatal(err)
		}
		wire, err := s.IssueOutcomeReport()
		if err != nil {
			t.Fatal(err)
		}
		if outcomeFirst {
			if err := s.DeliverOutcomeReport(wire); err != nil {
				t.Fatal(err)
			}
			if _, pending := s.Pending(); !pending {
				t.Fatal("self-reported outcome alone freed switch slot")
			}
			s.ObserveApplied(pathTxnID(3), true)
		} else {
			s.ObserveApplied(pathTxnID(3), true)
			if _, pending := s.Pending(); !pending {
				t.Fatal("applied observation alone freed switch slot")
			}
			if err := s.DeliverOutcomeReport(wire); err != nil {
				t.Fatal(err)
			}
		}
		if _, pending := s.Pending(); pending {
			t.Fatal("matching outcome and applied observation did not resolve")
		}
		if err := s.DeliverOutcomeReport(wire); err != wmproto.ErrReplay {
			t.Fatalf("duplicate Report accepted: %v", err)
		}
	}
}

func TestPathTransactionLocalRollbackWithoutControllerContact(t *testing.T) {
	s, edges := pathTxnFixture(t)
	if status := s.Propose(edges); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	ack, err := s.IssueAck()
	if err != nil || s.DeliverAck(ack) != nil {
		t.Fatalf("ack: %v", err)
	}
	if err := s.Associate(); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyForwarding(false); err != nil {
		t.Fatal(err)
	}
	// The controller sends nothing during the trial. Virtual local time alone
	// must restore the old parent when forwarding never succeeds.
	if err := s.Advance(pathTxnEpoch.Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if s.LocalParent != pathTxnID(2) || s.outcome.Status != wmproto.PathOutcomeRolledBack {
		t.Fatalf("local rollback failed: parent=%x outcome=%+v", s.LocalParent, s.outcome)
	}
	if status := s.Propose(edges); status != coord.ScheduleReconcileRequired {
		t.Fatalf("timed-out controller slot auto retried: %s", status)
	}
	wire, err := s.IssueOutcomeReport()
	if err != nil || s.DeliverOutcomeReport(wire) != nil {
		t.Fatalf("rollback report: %v", err)
	}
	if _, pending := s.Pending(); !pending {
		t.Fatal("rollback report alone freed slot")
	}
	s.ObserveApplied(pathTxnID(2), true)
	if _, pending := s.Pending(); pending {
		t.Fatal("verified rollback did not resolve slot")
	}
}

func TestPathTransactionLostAckAndLostOutcomeDoNotRetryBlindly(t *testing.T) {
	s, edges := pathTxnFixture(t)
	if status := s.Propose(edges); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	// Issue then drop the authenticated Ack. The agent never starts a trial.
	if _, err := s.IssueAck(); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance(pathTxnEpoch.Add(6 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if status := s.Propose(edges); status != coord.ScheduleReconcileRequired {
		t.Fatalf("lost Ack caused blind retry: %s", status)
	}
	if s.LocalParent != pathTxnID(2) || s.trial != nil {
		t.Fatal("lost Ack changed local parent")
	}

	// In a separate run the command succeeds, but the outcome Report is lost.
	s, edges = pathTxnFixture(t)
	if status := s.Propose(edges); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	ack, _ := s.IssueAck()
	if err := s.DeliverAck(ack); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance(pathTxnEpoch.Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err := s.Associate(); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyForwarding(true); err != nil {
		t.Fatal(err)
	}
	s.ObserveApplied(pathTxnID(3), true)
	if _, err := s.IssueOutcomeReport(); err != nil { // drop it
		t.Fatal(err)
	}
	if err := s.Advance(pathTxnEpoch.Add(6 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if status := s.Propose(edges); status != coord.ScheduleReconcileRequired {
		t.Fatalf("lost outcome caused blind retry: %s", status)
	}
	// A later retransmission and fresh applied observation reconcile, in
	// either arrival order. The same directive is never re-issued.
	wire, err := s.IssueOutcomeReport()
	if err != nil || s.DeliverOutcomeReport(wire) != nil {
		t.Fatalf("retransmitted outcome: %v", err)
	}
	s.ObserveApplied(pathTxnID(3), true)
	if _, pending := s.Pending(); pending {
		t.Fatal("retransmitted outcome did not reconcile")
	}
}

func TestPathTransactionReorderedReportsAndAuthenticatedTamper(t *testing.T) {
	s, edges := pathTxnFixture(t)
	if status := s.Propose(edges); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	ack, err := s.IssueAck()
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(nil), ack...)
	tampered[len(tampered)-1] ^= 1
	if err := s.DeliverAck(tampered); err != wmproto.ErrAuth {
		t.Fatalf("tampered Ack accepted: %v", err)
	}
	if err := s.DeliverAck(ack); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance(pathTxnEpoch.Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err := s.Associate(); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyForwarding(true); err != nil {
		t.Fatal(err)
	}
	oldReport, _ := s.IssueOutcomeReport()
	newReport, _ := s.IssueOutcomeReport()
	if err := s.DeliverOutcomeReport(newReport); err != nil {
		t.Fatal(err)
	}
	if err := s.DeliverOutcomeReport(oldReport); err != wmproto.ErrReplay {
		t.Fatalf("older outcome Report accepted after newer one: %v", err)
	}
	s.ObserveApplied(pathTxnID(3), true)
	if _, pending := s.Pending(); pending {
		t.Fatal("newer authenticated outcome did not reconcile")
	}
	if err := s.DeliverAck(ack); !errors.Is(err, wmproto.ErrStale) && !errors.Is(err, wmproto.ErrReplay) {
		t.Fatalf("old Ack accepted after newer Report: %v", err)
	}
}
