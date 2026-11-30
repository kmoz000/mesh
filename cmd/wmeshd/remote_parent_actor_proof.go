package main

import (
	"errors"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

// enableChallengedParentProof is the runtime boundary for remote AP proof.
// It changes only the actor's readback adapter; issuing a trial still needs
// the separate automatic-parent opt-in and all deterministic eligibility.
func enableChallengedParentProof(actor *controllerPathActor,
	queries parentProofQueryBuilder, send func(wmproto.NodeID, []byte) error,
	bindings map[wmproto.NodeID][6]byte) error {
	if actor == nil || actor.proof == nil {
		return errors.New("remote parent proof: actor unavailable")
	}
	if _, already := actor.proof.(postOutcomeParentProof); already {
		return errors.New("remote parent proof: adapter already installed")
	}
	proof := newChallengedParentReadback(actor.root, actor.proof,
		queries, send, bindings)
	if proof == nil {
		return errors.New("remote parent proof: exact station bindings unavailable")
	}
	actor.proof = proof
	return nil
}

// parentProofQueryBuilder is the authenticated Controller query boundary.
// Sending remains a separate injected operation so no packet socket I/O is
// done by the deterministic actor itself.
type parentProofQueryBuilder interface {
	BuildParentProofQuery(wmproto.NodeID, [6]byte, [6]byte, []byte, time.Time) (wmproto.ExchangeID, int, error)
}

const remoteProofWindow = 6 * time.Second

// postOutcomeParentProof adds a fresh remote AP readback to local root proof.
type postOutcomeParentProof interface {
	parentSideReadback
	RefreshParents([]controller.Node, time.Time)
	CanRecheck(wmproto.NodeID, wmproto.NodeID, [6]byte, controller.PathTrial, time.Time) bool
	StartChallenge(wmproto.NodeID, wmproto.NodeID, [6]byte, time.Time, time.Time) (remoteParentChallenge, bool)
	ObserveChallenge(remoteParentChallenge, time.Time) (time.Time, bool)
	ClearChallenge(remoteParentChallenge)
}

type activeRemoteChallenge struct {
	proof    remoteParentChallenge
	packet   []byte
	lastSend time.Time
	attempts int
}

// challengedParentReadback combines the existing local AP readback with
// authenticated remote AP reports. It authorizes an exact remote AP only
// when that parent owns the BSSID and the child's STA MAC is independently
// bound. A cached station sighting is never used as outcome proof.
type challengedParentReadback struct {
	root     wmproto.NodeID
	local    parentSideReadback
	queries  parentProofQueryBuilder
	send     func(wmproto.NodeID, []byte) error
	bindings map[wmproto.NodeID][6]byte
	parents  map[wmproto.NodeID]controller.Node
	now      time.Time
	active   *activeRemoteChallenge
}

func newChallengedParentReadback(root wmproto.NodeID, local parentSideReadback,
	queries parentProofQueryBuilder, send func(wmproto.NodeID, []byte) error,
	bindings map[wmproto.NodeID][6]byte) *challengedParentReadback {
	if root == (wmproto.NodeID{}) || local == nil || queries == nil || send == nil || len(bindings) == 0 {
		return nil
	}
	copyBindings := make(map[wmproto.NodeID][6]byte, len(bindings))
	for id, mac := range bindings {
		if id != root && id != (wmproto.NodeID{}) && validPathMAC(mac) {
			copyBindings[id] = mac
		}
	}
	if len(copyBindings) == 0 {
		return nil
	}
	return &challengedParentReadback{root: root, local: local,
		queries: queries, send: send, bindings: copyBindings}
}

func (p *challengedParentReadback) RefreshParents(nodes []controller.Node, now time.Time) {
	if p == nil {
		return
	}
	p.now = now
	p.parents = make(map[wmproto.NodeID]controller.Node, len(nodes))
	duplicate := make(map[wmproto.NodeID]bool)
	for _, node := range nodes {
		if _, exists := p.parents[node.ID]; exists {
			duplicate[node.ID] = true
		}
		p.parents[node.ID] = node
	}
	for id := range duplicate {
		delete(p.parents, id)
	}
}

func (p *challengedParentReadback) CanObserve(child, parent wmproto.NodeID, bssid [6]byte) bool {
	if p == nil {
		return false
	}
	if parent == p.root {
		return p.local.CanObserve(child, parent, bssid)
	}
	station, bound := p.bindings[child]
	n, known := p.parents[parent]
	if !bound || !known || !validPathMAC(station) || !validPathMAC(bssid) ||
		child == parent || n.ID != parent || n.Boot == (wmproto.BootID{}) ||
		n.Sequence == 0 || !n.HasPathTelemetry || !freshPathReport(n, p.now, 3*time.Second) ||
		n.PathTelemetry.NumAPBSS < 0 || n.PathTelemetry.NumAPBSS > len(n.PathTelemetry.APBSS) {
		return false
	}
	owned := 0
	for i := 0; i < n.PathTelemetry.NumAPBSS; i++ {
		if n.PathTelemetry.APBSS[i].BSSID == bssid {
			owned++
		}
	}
	return owned == 1
}

func (p *challengedParentReadback) Observe(child, parent wmproto.NodeID,
	bssid [6]byte, now time.Time) (time.Time, bool) {
	if p == nil || parent != p.root {
		return time.Time{}, false
	}
	return p.local.Observe(child, parent, bssid, now)
}

// CanRecheck requires both ends to report the expected attachment again
// before opening another readback window. A new challenge can verify a
// delayed outcome, but it cannot retry the radio switch.
func (p *challengedParentReadback) CanRecheck(child, parent wmproto.NodeID, bssid [6]byte,
	trial controller.PathTrial, after time.Time) bool {
	n, ok := p.parents[child]
	if !ok || n.Boot != trial.AgentBoot || !n.LastReport.After(after) ||
		!freshPathReport(n, p.now, 3*time.Second) || !n.HasPathTelemetry ||
		(n.PathOutcome != (wmproto.PathOutcome{}) && n.PathOutcome != trial.Outcome) ||
		n.NumLinks < 1 || n.NumLinks > len(n.Links) {
		return false
	}
	state := n.PathTelemetry.DirectiveState
	if !state.Present || state.TrialActive || state.HighestAcceptedID != trial.Directive.ID {
		return false
	}
	found := false
	for _, l := range n.Links[:n.NumLinks] {
		if l.Flags&wmproto.LinkBackhaul == 0 {
			continue
		}
		if found || l.LocalRadio != trial.Directive.Radio || l.Peer != bssid ||
			l.Flags&wmproto.LinkApprox != 0 || l.Flags&wmproto.LinkBidirectional == 0 ||
			l.Confidence < 200 || p.now.Sub(n.LastReport)+time.Duration(l.AgeMs)*time.Millisecond > 3*time.Second {
			return false
		}
		found = true
	}
	ap := p.parents[parent]
	return found && ap.LastReport.After(after) &&
		remoteReportStationVisible(ap, child, bssid, p.bindings, p.now, 3*time.Second)
}

// StartChallenge is called only after the child reports a terminal outcome.
// It retains the exact encoded Query even if the first send fails, allowing
// bounded retransmission of the same exchange without issuing a new proof.
func (p *challengedParentReadback) StartChallenge(child, parent wmproto.NodeID,
	bssid [6]byte, outcomeAt, now time.Time) (remoteParentChallenge, bool) {
	if p == nil || parent == p.root ||
		!now.After(outcomeAt) || !p.CanObserve(child, parent, bssid) {
		return remoteParentChallenge{}, false
	}
	station := p.bindings[child]
	n := p.parents[parent]
	if p.active != nil {
		prev := p.active.proof
		if prev.child != child || prev.parent != parent || prev.bssid != bssid || prev.parentBoot != n.Boot ||
			!prev.outcomeAt.Equal(outcomeAt) || n.Sequence <= prev.parentSeq || !now.After(prev.issuedAt.Add(remoteProofWindow)) {
			return remoteParentChallenge{}, false
		}
	}
	var buf [wmproto.MaxDatagram]byte
	exchange, length, err := p.queries.BuildParentProofQuery(parent, bssid, station, buf[:], now)
	if err != nil || length <= 0 || length > len(buf) {
		return remoteParentChallenge{}, false
	}
	challenge, ok := newRemoteParentChallenge(child, parent, n.Boot, n.Sequence,
		exchange, bssid, station, outcomeAt, now)
	if !ok {
		return remoteParentChallenge{}, false
	}
	p.active = &activeRemoteChallenge{proof: challenge, packet: append([]byte(nil), buf[:length]...)}
	p.sendActive(now)
	return challenge, true
}

func (p *challengedParentReadback) sendActive(now time.Time) {
	if p == nil || p.active == nil || p.active.attempts >= 3 {
		return
	}
	p.active.attempts++
	p.active.lastSend = now
	_ = p.send(p.active.proof.parent, append([]byte(nil), p.active.packet...))
}

// ObserveChallenge accepts only a post-challenge authenticated parent Report
// with an exact fresh-read proof. A missing or reordered response retains the
// challenge. Retries resend the same Query at one-second spacing, at most
// three times within the lifetime of that Query.
func (p *challengedParentReadback) ObserveChallenge(challenge remoteParentChallenge,
	now time.Time) (time.Time, bool) {
	if p == nil || p.active == nil || p.active.proof != challenge || now.IsZero() ||
		now.Before(challenge.issuedAt) || now.After(challenge.issuedAt.Add(remoteProofWindow)) {
		return time.Time{}, false
	}
	if n, known := p.parents[challenge.parent]; known &&
		challenge.matches(n, p.bindings, now) {
		return n.LastReport, true
	}
	if now.Sub(p.active.lastSend) >= time.Second {
		p.sendActive(now)
	}
	return time.Time{}, false
}

func (p *challengedParentReadback) ClearChallenge(challenge remoteParentChallenge) {
	if p != nil && p.active != nil && p.active.proof == challenge {
		p.active = nil
	}
}

var _ postOutcomeParentProof = (*challengedParentReadback)(nil)
