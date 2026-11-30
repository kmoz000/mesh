package agent_test

import (
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type trialNeighbor struct{ peer [6]byte }

func (n trialNeighbor) Links(dst []wmproto.LinkRecord, _ time.Time) int {
	dst[0] = wmproto.LinkRecord{LocalRadio: 3, Peer: n.peer, Confidence: 220,
		Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
	return 1
}

type trialSource struct{ candidate pathtelemetry.Candidate }

func (s trialSource) Snapshot(time.Time) (pathtelemetry.Extras, bool) {
	var x pathtelemetry.Extras
	x.Candidates[0] = s.candidate
	x.NumCandidates = 1
	return x, true
}

type trialExecutor struct {
	queued wmproto.PathDirective
	state  agent.PathTrialSnapshot
}

func (e *trialExecutor) Queue(d wmproto.PathDirective) bool {
	e.queued = d
	e.state = agent.PathTrialSnapshot{Outcome: wmproto.PathOutcome{ID: d.ID,
		Status: wmproto.PathOutcomeAccepted}, Active: true}
	return true
}

func (e *trialExecutor) Snapshot() agent.PathTrialSnapshot { return e.state }

func TestAgentV3DirectiveQueueOutcomeAndWatermarkRoundTrip(t *testing.T) {
	now := time.Unix(8000, 0)
	from := [6]byte{2, 1, 2, 3, 4, 5}
	target := [6]byte{2, 1, 2, 3, 4, 6}
	c := newController(t)
	c.EnableProtocolV3()
	c.EnablePathDirectivesExperimental()
	exec := &trialExecutor{state: agent.PathTrialSnapshot{Readiness: pathtelemetry.TrialReadiness{
		Present: true, Radio: 3, CurrentBSSID: from, TargetBSSID: target,
		FrequencyMHz: 6595}}}
	ag, err := agent.New(agent.Config{Network: netID, Self: agentID, Controller: ctrlID,
		KeyID: 3, Key: key, Neighbors: trialNeighbor{peer: from},
		PathTelemetry: trialSource{candidate: pathtelemetry.Candidate{BSSID: target,
			Radio: 3, FrequencyMHz: 6595, SignalDBm: -45, SSID: "wmesh-bh",
			Security: pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true,
				PMF: 2, PMFKnown: true}}},
		PathTrial: exec, ProtocolV3: true, RNG: &seqReader{n: 100}})
	if err != nil {
		t.Fatal(err)
	}
	prove(t, c, ag, now)
	exchange(t, c, ag, now)
	var nodes [1]controller.Node
	c.Nodes(nodes[:])
	d := wmproto.PathDirective{ID: 7, TargetNode: ctrlID, TargetBSSID: target,
		Radio: 3, FrequencyMHz: 6595, TrialSeconds: 10}
	if err := c.ArmPathDirective(agentID, nodes[0].Boot, nodes[0].Sequence, from, d, now); err != nil {
		t.Fatal(err)
	}
	// Lose the first directive Ack. The controller may reissue only the same
	// ID on a later authenticated exchange, and the agent queues it once.
	var lostQuery, lostReportBuf, lostAckBuf [wmproto.MaxDatagram]byte
	lostAt := now.Add(time.Second)
	lostN, err := c.BuildPinned(agentID, lostQuery[:], lostAt)
	if err != nil {
		t.Fatal(err)
	}
	lostReport, err := ag.HandleInbound(lostQuery[:lostN], lostReportBuf[:], lostAt)
	if err != nil {
		t.Fatal(err)
	}
	_, lostVerdict, lostAck, err := c.HandleInbound(lostReport, lostAckBuf[:], lostAt)
	if err != nil || lostVerdict != wmproto.VerdictFresh || len(lostAck) == 0 || exec.queued.ID != 0 {
		t.Fatalf("lost command setup failed: verdict=%v err=%v", lostVerdict, err)
	}
	exchange(t, c, ag, now.Add(1500*time.Millisecond)) // retried Ack carries directive
	if exec.queued != d {
		t.Fatalf("authenticated directive not queued: %+v", exec.queued)
	}
	exchange(t, c, ag, now.Add(2*time.Second)) // accepted, trial active
	c.Nodes(nodes[:])
	if nodes[0].PathOutcome.ID != d.ID || nodes[0].PathOutcome.Status != wmproto.PathOutcomeAccepted ||
		!nodes[0].PathTelemetry.DirectiveState.TrialActive ||
		nodes[0].PathTelemetry.DirectiveState.HighestAcceptedID != d.ID {
		t.Fatalf("accepted state missing: %+v", nodes[0])
	}
	exec.state = agent.PathTrialSnapshot{Outcome: wmproto.PathOutcome{ID: d.ID,
		Status: wmproto.PathOutcomeApplied, ObservedBSSID: target}}
	// Deliver the terminal Report but lose its Ack. The next Report must
	// repeat the same outcome; only an authenticated Ack may clear it.
	var q, reportBuf, ackBuf [wmproto.MaxDatagram]byte
	qn, err := c.BuildPinned(agentID, q[:], now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	report, err := ag.HandleInbound(q[:qn], reportBuf[:], now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	_, verdict, ack, err := c.HandleInbound(report, ackBuf[:], now.Add(3*time.Second))
	if err != nil || verdict != wmproto.VerdictFresh || len(ack) == 0 {
		t.Fatalf("terminal Report refused: %v %v", verdict, err)
	}
	c.Nodes(nodes[:])
	if nodes[0].PathOutcome != exec.state.Outcome || nodes[0].PathTelemetry.DirectiveState.TrialActive {
		t.Fatalf("terminal state missing: %+v", nodes[0])
	}
	if err := c.ResolvePathDirective(agentID, target, now.Add(3100*time.Millisecond), now.Add(3100*time.Millisecond)); err != nil {
		t.Fatalf("independent target observation did not resolve: %v", err)
	}
	exchange(t, c, ag, now.Add(4*time.Second)) // repeat until the new Ack arrives
	c.Nodes(nodes[:])
	if nodes[0].PathOutcome != exec.state.Outcome {
		t.Fatal("lost Ack erased terminal outcome")
	}
	exchange(t, c, ag, now.Add(5*time.Second))
	c.Nodes(nodes[:])
	if nodes[0].PathOutcome != (wmproto.PathOutcome{}) {
		t.Fatal("Acked terminal outcome was not cleared")
	}
}

func TestPathTrialWorkerIsBoundedAndAsynchronous(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	w := agent.NewPathTrialWorker(func(d wmproto.PathDirective) wmproto.PathOutcome {
		close(entered)
		<-release
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeApplied,
			ObservedBSSID: d.TargetBSSID}
	})
	d := wmproto.PathDirective{ID: 8, TargetBSSID: [6]byte{2, 1, 2, 3, 4, 9}}
	if !w.Queue(d) {
		t.Fatal("first trial rejected")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	if w.Queue(wmproto.PathDirective{ID: 9}) {
		t.Fatal("accepted concurrent trial")
	}
	if s := w.Snapshot(); !s.Active || s.Outcome.Status != wmproto.PathOutcomeAccepted {
		t.Fatalf("missing active state: %+v", s)
	}
	close(release)
	deadline := time.After(time.Second)
	for {
		if s := w.Snapshot(); !s.Active {
			if s.Outcome.Status != wmproto.PathOutcomeApplied || s.Outcome.ObservedBSSID != d.TargetBSSID {
				t.Fatalf("wrong terminal outcome: %+v", s)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("worker did not finish")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if w.Queue(d) {
		t.Fatal("replayed directive accepted")
	}
}

func TestPathTrialWorkerControllerRestartWaitsForOldTrial(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	w := agent.NewPathTrialWorker(func(d wmproto.PathDirective) wmproto.PathOutcome {
		entered <- struct{}{}
		<-release
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRolledBack,
			ObservedBSSID: [6]byte{2, 1, 2, 3, 4, 5}}
	})
	if !w.Queue(wmproto.PathDirective{ID: 9}) {
		t.Fatal("old controller trial rejected")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("old trial did not start")
	}
	w.ControllerEpochChanged()
	if w.Queue(wmproto.PathDirective{ID: 1}) {
		t.Fatal("new controller command admitted during old trial")
	}
	close(release)
	deadline := time.After(time.Second)
	for {
		s := w.Snapshot()
		if !s.Active {
			if s.Outcome != (wmproto.PathOutcome{}) {
				t.Fatalf("old outcome leaked into new controller epoch: %+v", s)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("old trial did not terminate")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if !w.Queue(wmproto.PathDirective{ID: 1}) {
		t.Fatal("new controller ID namespace stayed locked after old trial")
	}
}

func TestPathTrialWorkerRequiresExactLocalReadiness(t *testing.T) {
	w := agent.NewPathTrialWorker(func(d wmproto.PathDirective) wmproto.PathOutcome {
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
	})
	w.RequireReadiness()
	d := wmproto.PathDirective{ID: 12, Radio: 3, TargetBSSID: [6]byte{2, 1, 2, 3, 4, 6}, FrequencyMHz: 5955}
	if w.Queue(d) || w.Snapshot().Readiness.Present {
		t.Fatal("worker accepted a directive without readiness")
	}
	w.SetReadiness(pathtelemetry.TrialReadiness{Present: true, Radio: 3,
		CurrentBSSID: [6]byte{2, 1, 2, 3, 4, 5}, TargetBSSID: d.TargetBSSID,
		FrequencyMHz: 5180})
	if w.Queue(d) {
		t.Fatal("wrong target frequency accepted")
	}
	w.SetReadiness(pathtelemetry.TrialReadiness{Present: true, Radio: 3,
		CurrentBSSID: [6]byte{2, 1, 2, 3, 4, 5}, TargetBSSID: d.TargetBSSID,
		FrequencyMHz: d.FrequencyMHz})
	if !w.Queue(d) {
		t.Fatal("exact ready directive rejected")
	}
}

func TestControllerEpochClearsQualifiedTrialReadiness(t *testing.T) {
	w := agent.NewQualifiedPathTrialWorker(func(d wmproto.PathDirective, _ [6]byte) wmproto.PathOutcome {
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
	})
	d := wmproto.PathDirective{ID: 1, Radio: 3, TargetBSSID: [6]byte{2, 1, 2, 3, 4, 6}, FrequencyMHz: 5955}
	w.SetReadiness(pathtelemetry.TrialReadiness{Present: true, Radio: 3,
		CurrentBSSID: [6]byte{2, 1, 2, 3, 4, 5}, TargetBSSID: d.TargetBSSID,
		FrequencyMHz: d.FrequencyMHz})
	if !w.Snapshot().Readiness.Present {
		t.Fatal("fresh readiness not advertised")
	}
	w.ControllerEpochChanged()
	if w.Snapshot().Readiness.Present || w.Queue(d) {
		t.Fatal("old controller readiness survived epoch change")
	}
}

func TestQualifiedTrialWorkerPassesCurrentBSSIDSnapshot(t *testing.T) {
	observed := make(chan [6]byte, 1)
	w := agent.NewQualifiedPathTrialWorker(func(d wmproto.PathDirective, current [6]byte) wmproto.PathOutcome {
		observed <- current
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
	})
	current := [6]byte{2, 1, 2, 3, 4, 5}
	target := [6]byte{2, 1, 2, 3, 4, 6}
	w.SetReadiness(pathtelemetry.TrialReadiness{Present: true, Radio: 3,
		CurrentBSSID: current, TargetBSSID: target, FrequencyMHz: 5955})
	if !w.Queue(wmproto.PathDirective{ID: 15, Radio: 3, TargetBSSID: target, FrequencyMHz: 5955}) {
		t.Fatal("qualified directive rejected")
	}
	select {
	case got := <-observed:
		if got != current {
			t.Fatalf("runner saw current %x, want %x", got, current)
		}
	case <-time.After(time.Second):
		t.Fatal("runner did not start")
	}
}
