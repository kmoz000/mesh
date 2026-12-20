package controller

import (
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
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
	n.PathTelemetry.TrialReadiness = pathtelemetry.TrialReadiness{Present: true,
		Radio: testPathDirective().Radio, CurrentBSSID: pathFromBSSID(),
		TargetBSSID:  testPathDirective().TargetBSSID,
		FrequencyMHz: testPathDirective().FrequencyMHz}
	return c, cfg, n
}

func pathFromBSSID() [6]byte { return [6]byte{2, 3, 4, 5, 6, 8} }

func testPathDirective() wmproto.PathDirective {
	return wmproto.PathDirective{ID: 17, TargetNode: ctlSelf,
		TargetBSSID: [6]byte{2, 3, 4, 5, 6, 7}, Radio: 3,
		FrequencyMHz: 6595, TrialSeconds: 15}
}

func TestHasPendingPathTrialTracksControllerRegistry(t *testing.T) {
	now := time.Unix(1000, 0)
	c, cfg, n := testPathController(t, now)
	if c.HasPendingPathTrial() {
		t.Fatal("new controller reported a pending trial")
	}
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence,
		pathFromBSSID(), testPathDirective(), now); err != nil {
		t.Fatal(err)
	}
	if !c.HasPendingPathTrial() {
		t.Fatal("actor restart could miss retained controller transaction")
	}
	cfg.pathTrial.active = false
	if c.HasPendingPathTrial() {
		t.Fatal("resolved controller transaction remained pending")
	}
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
	n.PathTelemetry.TrialReadiness.Present = false
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("absent agent trial readiness: %v", err)
	}
	n.PathTelemetry.TrialReadiness.Present = true
	n.PathTelemetry.TrialReadiness.CurrentBSSID = d.TargetBSSID
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("wrong readiness source: %v", err)
	}
	n.PathTelemetry.TrialReadiness.CurrentBSSID = from
	n.PathTelemetry.TrialReadiness.Radio++
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("wrong readiness radio: %v", err)
	}
	n.PathTelemetry.TrialReadiness.Radio = d.Radio
	n.PathTelemetry.TrialReadiness.TargetBSSID = from
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("wrong readiness target: %v", err)
	}
	n.PathTelemetry.TrialReadiness.TargetBSSID = d.TargetBSSID
	n.PathTelemetry.TrialReadiness.FrequencyMHz++
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("wrong readiness frequency: %v", err)
	}
	n.PathTelemetry.TrialReadiness.FrequencyMHz = d.FrequencyMHz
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
	c.recordPathOutcome(cfg, applied, now.Add(2050*time.Millisecond))
	if !cfg.pathTrial.outcomeAt.Equal(now.Add(2 * time.Second)) {
		t.Fatal("repeated terminal report invalidated a pending parent proof")
	}
	n.LastReport = now.Add(2050 * time.Millisecond)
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
	n.PathOutcome = wmproto.PathOutcome{} // agent received Ack before independent readback
	if err := c.ResolvePathDirective(ctlAgent, d.TargetBSSID,
		now.Add(1500*time.Millisecond), now.Add(2100*time.Millisecond)); err != ErrPathNotReady {
		t.Fatalf("pre-outcome station sighting resolved trial: %v", err)
	}
	if err := c.ResolvePathDirective(ctlAgent, d.TargetBSSID,
		now.Add(2100*time.Millisecond), now.Add(2100*time.Millisecond)); err != nil {
		t.Fatalf("independently verified resolution: %v", err)
	}
	if _, ok := c.PendingPathTrial(ctlAgent); ok {
		t.Fatal("resolved trial still pending")
	}
	h.Sequence++
	if err := c.checkPathOutcome(cfg, h, applied); err != nil {
		t.Fatalf("identical terminal Report after resolution rejected: %v", err)
	}
	altered := applied
	altered.ID++
	if err := c.checkPathOutcome(cfg, h, altered); err != ErrPathOutcome {
		t.Fatalf("altered outcome after resolution accepted: %v", err)
	}
	n.Sequence++
	n.LastReport = now.Add(3 * time.Second)
	next := d
	next.ID++
	n.PathOutcome = applied // a repeated terminal Report still blocks a new command
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, next, now.Add(3*time.Second)); err != ErrPathNotReady {
		t.Fatalf("new directive armed before terminal outcome Ack: %v", err)
	}
	n.PathOutcome = wmproto.PathOutcome{}
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, next, now.Add(3*time.Second)); err != nil {
		t.Fatalf("fresh next command after outcome clearance: %v", err)
	}
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, from, d, now); err != ErrPathNotReady {
		t.Fatalf("replayed directive ID: %v", err)
	}
}

func TestPathDirectiveTravelsOnlyInFreshV3Ack(t *testing.T) {
	now := time.Unix(1000, 0)
	c, cfg, n := testPathController(t, now)
	d := testPathDirective()
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, pathFromBSSID(), d, now); err != nil {
		t.Fatal(err)
	}
	var session [32]byte
	session[0] = 7
	cfg.keys[0].codec.SetSession(session)
	peer, err := wmproto.NewCodec(ctlNet, 1, ctlKey)
	if err != nil {
		t.Fatal(err)
	}
	peer.SetSession(session)
	report := wmproto.Header{WireVersion: 3, MaxVersion: 3, Type: wmproto.Report,
		Boot: n.Boot, Sequence: n.Sequence + 1, Exchange: wmproto.ExchangeID{9}}
	var wire [wmproto.MaxDatagram]byte
	length, err := c.buildAck(cfg, 0, report, wire[:], now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	h, body, err := peer.Decode(wire[:length], ctlSelf)
	if err != nil || h.WireVersion != 3 {
		t.Fatalf("v3 Ack decode: header=%+v err=%v", h, err)
	}
	var ack wmproto.AckBodyV3
	if err := wmproto.ParseAckV3(body, &ack); err != nil || !ack.HasDirective || ack.Directive != d ||
		ack.ReportSeq != report.Sequence || ack.AgentBoot != report.Boot {
		t.Fatalf("directive not bound to Report: ack=%+v err=%v", ack, err)
	}
	if cfg.pathTrial.lastIssuedReportSeq != report.Sequence || cfg.pathTrial.firstIssuedAt.IsZero() {
		t.Fatal("issued Ack did not mark pending transaction")
	}
	if c.ExpireUnissuedPathDirective(ctlAgent, n.Boot, d.ID, now.Add(time.Minute)) {
		t.Fatal("released a command after its first ACK was built")
	}
}

func TestWithdrawnReadinessPreventsFirstIssueAndExpiredQueueCanBeReleased(t *testing.T) {
	now := time.Unix(1000, 0)
	c, cfg, n := testPathController(t, now)
	d := testPathDirective()
	if err := c.ArmPathDirective(ctlAgent, n.Boot, n.Sequence, pathFromBSSID(), d, now); err != nil {
		t.Fatal(err)
	}
	cfg.keys[0].codec.SetSession([32]byte{7})
	n.Sequence++
	n.LastReport = now.Add(time.Second)
	n.PathTelemetry.TrialReadiness.Present = false
	report := wmproto.Header{WireVersion: 3, MaxVersion: 3, Type: wmproto.Report,
		Boot: n.Boot, Sequence: n.Sequence, Exchange: wmproto.ExchangeID{9}}
	var wire [wmproto.MaxDatagram]byte
	length, err := c.buildAck(cfg, 0, report, wire[:], n.LastReport)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := wmproto.NewCodec(ctlNet, 1, ctlKey)
	if err != nil {
		t.Fatal(err)
	}
	peer.SetSession([32]byte{7})
	_, body, err := peer.Decode(wire[:length], ctlSelf)
	if err != nil {
		t.Fatal(err)
	}
	var ack wmproto.AckBodyV3
	if err := wmproto.ParseAckV3(body, &ack); err != nil || ack.HasDirective || !cfg.pathTrial.firstIssuedAt.IsZero() {
		t.Fatalf("withdrawn child received a directive: %+v, %v", ack, err)
	}
	deadline := now.Add(pathCommandQueueLifetime)
	late := deadline.Add(time.Nanosecond)
	if c.ExpireUnissuedPathDirective(ctlAgent, n.Boot, d.ID, deadline) ||
		c.ExpireUnissuedPathDirective(ctlAgent, wmproto.BootID{99}, d.ID, late) ||
		c.ExpireUnissuedPathDirective(ctlAgent, n.Boot, d.ID+1, late) {
		t.Fatal("expired the wrong command or expired within send window")
	}
	if !c.ExpireUnissuedPathDirective(ctlAgent, n.Boot, d.ID, late) || c.HasPendingPathTrial() || cfg.lastPathDirectiveID != d.ID {
		t.Fatal("expired unsent command still active or replay floor lost")
	}
}
