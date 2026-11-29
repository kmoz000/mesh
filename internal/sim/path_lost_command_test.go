package sim

import (
	"testing"
	"time"

	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/wmproto"
)

func TestLostCommandProofAndDelayedAck(t *testing.T) {
	for _, observationFirst := range []bool{false, true} {
		s, edges := pathTxnFixture(t)
		if got := s.Propose(edges); got != coord.ScheduleReady {
			t.Fatal(got)
		}
		ack, err := s.IssueAck()
		if err != nil {
			t.Fatal(err)
		}
		// The command datagram is lost. A later same-boot Report carries the
		// explicit zero gate watermark, advancing the Ack-bound sequence.
		if err := s.Advance(pathTxnEpoch.Add(100 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		wire, err := s.IssueStateReport()
		if err != nil {
			t.Fatal(err)
		}
		if observationFirst {
			s.ObserveApplied(pathTxnID(2), true)
		}
		if err := s.DeliverStateReport(wire); err != nil {
			t.Fatal(err)
		}
		if !observationFirst {
			if _, pending := s.Pending(); !pending {
				t.Fatal("report alone freed slot")
			}
			s.ObserveApplied(pathTxnID(2), true)
		}
		if _, pending := s.Pending(); pending {
			t.Fatal("lost command did not reconcile")
		}
		if err := s.DeliverAck(ack); err != wmproto.ErrStale {
			t.Fatalf("delayed Ack accepted: %v", err)
		}
		if err := s.DeliverStateReport(wire); err != wmproto.ErrReplay {
			t.Fatalf("duplicate report accepted: %v", err)
		}
	}
}

func TestAcceptedOrActiveCommandCannotUseLostCommandProof(t *testing.T) {
	s, edges := pathTxnFixture(t)
	if got := s.Propose(edges); got != coord.ScheduleReady {
		t.Fatal(got)
	}
	ack, _ := s.IssueAck()
	if err := s.DeliverAck(ack); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance(pathTxnEpoch.Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	wire, err := s.IssueStateReport()
	if err != nil || s.DeliverStateReport(wire) != nil {
		t.Fatalf("state: %v", err)
	}
	s.ObserveApplied(pathTxnID(2), true)
	if _, pending := s.Pending(); !pending {
		t.Fatal("active accepted command was freed")
	}
	if err := s.Advance(pathTxnEpoch.Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Drop rollback outcome; the prior gate watermark still blocks the lost
	// command path even after the local trial has ended.
	if _, err := s.IssueOutcomeReport(); err != nil {
		t.Fatal(err)
	}
	s.ObserveApplied(pathTxnID(2), true)
	if _, pending := s.Pending(); !pending {
		t.Fatal("lost rollback outcome freed slot")
	}
}
