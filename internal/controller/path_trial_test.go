package controller

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

func testPathController(t *testing.T, now time.Time) (*Controller, *agentCfg, *Node) {
	t.Helper()
	c, err := New(ctlNet, ctlSelf, &seqReader{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddAgent(ctlAgent, 1, ctlKey); err != nil {
		t.Fatal(err)
	}
	c.EnableProtocolV3()
	c.EnablePathDirectivesExperimental()
	cfg := c.findAgent(ctlAgent)
	boot := wmproto.BootID{4}
	cfg.havePinned, cfg.pinnedBoot = true, boot
	c.nodes[0] = nodeRecord{used: true, Node: Node{ID: ctlAgent, Boot: boot,
		Sequence: 10, LastReport: now, HasPathTelemetry: true}}
	n := &c.nodes[0].Node
	n.NumLinks = 1
	n.Links[0] = wmproto.LinkRecord{Peer: pathFromBSSID(), Confidence: 220,
		Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
	n.PathTelemetry.NumCandidates = 1
	n.PathTelemetry.Candidates[0].BSSID = testPathDirective().TargetBSSID
	n.PathTelemetry.Candidates[0].Radio = testPathDirective().Radio
	n.PathTelemetry.Candidates[0].FrequencyMHz = testPathDirective().FrequencyMHz
	n.PathTelemetry.Candidates[0].SSID = "wmesh-bh"
	n.PathTelemetry.Candidates[0].Security.AKMKnown = true
	n.PathTelemetry.Candidates[0].Security.AKM = 1
	n.PathTelemetry.Candidates[0].Security.PMFKnown = true
	n.PathTelemetry.Candidates[0].Security.PMF = 2
	return c, cfg, n
}

func pathFromBSSID() [6]byte { return [6]byte{2, 3, 4, 5, 6, 8} }

func testPathDirective() wmproto.PathDirective {
	return wmproto.PathDirective{ID: 17, TargetNode: ctlSelf,
		TargetBSSID: [6]byte{2, 3, 4, 5, 6, 7}, Radio: 3,
		FrequencyMHz: 6595, TrialSeconds: 15}
}

func TestPathDirectiveRequiresSeparateGateFreshExactBootAndOnePending(t *testing.T) {
	now := time.Unix(1000, 0)
	c, cfg, n := testPathController(t, now)
	from := pathFromBSSID()
	d := testPathDirective()
	c.pathDirectives = false
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("ungated directive: %v", err)
	}
	c.pathDirectives = true
	if err := c.ArmPathDirective(ctlAgent, wmproto.BootID{9}, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("wrong boot: %v", err)
	}
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence-1, from, d, now); err != ErrPathNotReady {
		t.Fatalf("old report: %v", err)
	}
	n.PathTelemetry.Candidates[0].Security.PMFKnown = false
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("unknown candidate PMF: %v", err)
	}
	n.PathTelemetry.Candidates[0].Security.PMFKnown = true
	n.PathTelemetry.Candidates[0].AgeMS = 5000
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("stale candidate: %v", err)
	}
	n.PathTelemetry.Candidates[0].AgeMS = 0
	n.Links[0].Flags &^= wmproto.LinkBidirectional
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("one-sided current link: %v", err)
	}
	n.Links[0].Flags |= wmproto.LinkBidirectional
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != nil {
		t.Fatal(err)
	}
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathPending {
		t.Fatalf("second command while pending: %v", err)
	}
	if cfg.pathTrial.directive != d || cfg.lastPathDirectiveID != d.ID {
		t.Fatal("pending directive identity lost")
	}
	if _, ok := c.PendingPathTrial(ctlAgent); !ok {
		t.Fatal("pending directive not visible")
	}
}

func TestPathOutcomeNeedsIssuedCommandExactBSSIDAndIndependentResolution(t *testing.T) {
	now := time.Unix(1000, 0)
	c, cfg, n := testPathController(t, now)
	from := pathFromBSSID()
	d := testPathDirective()
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != nil {
		t.Fatal(err)
	}
	h := wmproto.Header{WireVersion: 3, Type: wmproto.Report, Sender: ctlAgent,
		Boot: n.Boot, Sequence: n.Sequence + 2}
	applied := wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeApplied,
		ObservedBSSID: d.TargetBSSID}
	if err := c.checkPathOutcome(cfg, h, applied); err != ErrPathOutcome {
		t.Fatalf("outcome before issuance: %v", err)
	}
	cfg.pathTrial.firstIssuedAt = now.Add(time.Second)
	cfg.pathTrial.lastIssuedReportSeq = n.Sequence + 1
	wrong := applied
	wrong.ObservedBSSID = from
	if err := c.checkPathOutcome(cfg, h, wrong); err != ErrPathOutcome {
		t.Fatalf("wrong observed target: %v", err)
	}
	h.Sequence = cfg.pathTrial.lastIssuedReportSeq
	if err := c.checkPathOutcome(cfg, h, applied); err != ErrPathOutcome {
		t.Fatalf("outcome on command Report: %v", err)
	}
	h.Sequence++
	if err := c.checkPathOutcome(cfg, h, applied); err != nil {
		t.Fatalf("valid later outcome: %v", err)
	}
	c.recordPathOutcome(cfg, applied, now.Add(2*time.Second))
	n.LastReport = now.Add(2 * time.Second)
	n.PathOutcome = applied
	if err := c.ResolvePathDirective(ctlAgent, d.TargetBSSID,
		now.Add(2*time.Second), now.Add(2*time.Second)); err != ErrPathNotReady {
		t.Fatalf("resolved without agent trial state: %v", err)
	}
	n.PathTelemetry.DirectiveState.Present = true
	n.PathTelemetry.DirectiveState.HighestAcceptedID = d.ID
	if err := c.ResolvePathDirective(ctlAgent, from,
		now.Add(2*time.Second), now.Add(2*time.Second)); err != ErrPathNotReady {
		t.Fatalf("resolved with old BSSID: %v", err)
	}
	if err := c.ResolvePathDirective(ctlAgent, d.TargetBSSID,
		now.Add(2*time.Second), now.Add(2*time.Second)); err != nil {
		t.Fatalf("independently verified resolution: %v", err)
	}
	if _, ok := c.PendingPathTrial(ctlAgent); ok {
		t.Fatal("resolved trial still pending")
	}
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("replayed directive ID: %v", err)
	}
}
