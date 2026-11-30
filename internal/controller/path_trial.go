package controller

import (
	"errors"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

const pathCommandQueueLifetime = 10 * time.Second

var (
	ErrPathNotReady = errors.New("controller: path directive is not ready")
	ErrPathPending  = errors.New("controller: path directive needs reconciliation")
	ErrPathOutcome  = errors.New("controller: path outcome does not match pending directive")
)

type pathTrialState struct {
	active              bool
	agentBoot           wmproto.BootID
	afterSeq            uint64
	fromBSSID           [6]byte
	directive           wmproto.PathDirective
	queuedAt            time.Time
	firstIssuedAt       time.Time
	lastIssuedReportSeq uint64
	outcome             wmproto.PathOutcome
	outcomeAt           time.Time
}

// PathTrial is a read-only transaction view. An outcome is agent-reported;
// success requires a later, independent applied-association observation.
type PathTrial struct {
	Directive     wmproto.PathDirective
	AgentBoot     wmproto.BootID
	FromBSSID     [6]byte
	QueuedAt      time.Time
	FirstIssuedAt time.Time
	Outcome       wmproto.PathOutcome
	OutcomeAt     time.Time
}

// EnablePathDirectivesExperimental is a second gate beyond v3 negotiation.
// The controller enables it only when automatic parent trials are configured.
func (c *Controller) EnablePathDirectivesExperimental() {
	if c.protocolV3 {
		c.pathDirectives = true
	}
}

// ArmPathDirective queues one already-verified target for the next fresh v3
// Report. The caller must independently verify candidate ownership, security,
// reachability, applied tree and local rollback eligibility. This method
// checks that the command is bound to the exact fresh agent report and boot;
// it cannot by itself authorize a radio change.
func (c *Controller) ArmPathDirective(id wmproto.NodeID, boot wmproto.BootID,
	reportSeq uint64, fromBSSID [6]byte, directive wmproto.PathDirective,
	now time.Time) error {
	if !c.protocolV3 || !c.pathDirectives || now.IsZero() ||
		fromBSSID == ([6]byte{}) || fromBSSID[0]&1 != 0 ||
		fromBSSID == directive.TargetBSSID || directive.TargetNode == id {
		return ErrPathNotReady
	}
	var encoded [wmproto.AckBodySizeV3]byte
	if _, err := wmproto.AppendAckV3(encoded[:0], &wmproto.AckBodyV3{
		AckBody:      wmproto.AckBody{AgentBoot: boot, ReportSeq: reportSeq},
		HasDirective: true, Directive: directive,
	}); err != nil {
		return ErrPathNotReady
	}
	cfg := c.findAgent(id)
	n := c.find(id)
	if cfg == nil || n == nil || !cfg.havePinned || cfg.pinnedBoot != boot ||
		n.Boot != boot || n.Sequence != reportSeq ||
		!n.ReadyForPathDirective(fromBSSID, directive, now) {
		return ErrPathNotReady
	}
	if cfg.pathTrial.active {
		return ErrPathPending
	}
	if directive.ID <= cfg.lastPathDirectiveID {
		return ErrPathNotReady
	}
	cfg.pathTrial = pathTrialState{active: true, agentBoot: boot, afterSeq: reportSeq,
		fromBSSID: fromBSSID, directive: directive, queuedAt: now}
	cfg.lastPathDirectiveID = directive.ID
	return nil
}

// ReadyForPathDirective checks the child report used to queue or issue a
// directive. Readiness can disappear between those two authenticated reports.
func (n *Node) ReadyForPathDirective(from [6]byte, d wmproto.PathDirective, now time.Time) bool {
	return n != nil && !n.Stale && !n.TelemetryStale && n.PathOutcome == (wmproto.PathOutcome{}) &&
		!n.LastReport.IsZero() && !n.LastReport.After(now) && now.Sub(n.LastReport) <= 3*time.Second &&
		currentBackhaulBSSID(n, from) && trialReadinessMatches(n.PathTelemetry.TrialReadiness, from, d) &&
		freshPathCandidate(n, d, now)
}

// ExpireUnissuedPathDirective clears a queued command only after its ACK
// issuance window has closed and the controller has never built an ACK for it.
func (c *Controller) ExpireUnissuedPathDirective(id wmproto.NodeID, boot wmproto.BootID, directiveID uint64, now time.Time) bool {
	cfg := c.findAgent(id)
	if cfg == nil {
		return false
	}
	p := &cfg.pathTrial
	if !p.active || p.agentBoot != boot || p.directive.ID != directiveID || !p.firstIssuedAt.IsZero() ||
		p.outcome != (wmproto.PathOutcome{}) || !now.After(p.queuedAt.Add(pathCommandQueueLifetime)) {
		return false
	}
	*p = pathTrialState{}
	return true
}

func trialReadinessMatches(r pathtelemetry.TrialReadiness, from [6]byte, d wmproto.PathDirective) bool {
	return r.Present && r.CurrentBSSID == from && r.TargetBSSID == d.TargetBSSID &&
		r.Radio == d.Radio && r.FrequencyMHz == d.FrequencyMHz
}

func currentBackhaulBSSID(n *Node, bssid [6]byte) bool {
	for i := 0; i < n.NumLinks && i < len(n.Links); i++ {
		l := n.Links[i]
		if l.Peer == bssid && l.Flags&(wmproto.LinkBackhaul|wmproto.LinkBidirectional) ==
			(wmproto.LinkBackhaul|wmproto.LinkBidirectional) &&
			l.Flags&wmproto.LinkApprox == 0 && l.Confidence >= 200 && l.AgeMs <= 3000 {
			return true
		}
	}
	return false
}

func freshPathCandidate(n *Node, d wmproto.PathDirective, now time.Time) bool {
	if !n.HasPathTelemetry || n.PathTelemetry.NumCandidates < 0 ||
		n.PathTelemetry.NumCandidates > len(n.PathTelemetry.Candidates) {
		return false
	}
	for i := 0; i < n.PathTelemetry.NumCandidates; i++ {
		v := n.PathTelemetry.Candidates[i]
		if v.BSSID == d.TargetBSSID && v.Radio == d.Radio &&
			v.FrequencyMHz == d.FrequencyMHz && v.SSID != "" &&
			v.Security.AKMKnown && v.Security.PMFKnown &&
			time.Duration(v.AgeMS)*time.Millisecond+now.Sub(n.LastReport) <= 3*time.Second &&
			v.AgeMS <= pathtelemetry.MaxAgeMS {
			return true
		}
	}
	return false
}

func (c *Controller) PendingPathTrial(id wmproto.NodeID) (PathTrial, bool) {
	cfg := c.findAgent(id)
	if cfg == nil || !cfg.pathTrial.active {
		return PathTrial{}, false
	}
	p := cfg.pathTrial
	return PathTrial{Directive: p.directive, AgentBoot: p.agentBoot,
		FromBSSID: p.fromBSSID, QueuedAt: p.queuedAt,
		FirstIssuedAt: p.firstIssuedAt, Outcome: p.outcome, OutcomeAt: p.outcomeAt}, true
}

// HasPendingPathTrial lets a newly constructed actor fail closed if the
// controller retained a command that the actor has not reconciled. The
// controller's agent registry, not a possibly stale topology snapshot, is
// authoritative for this check.
func (c *Controller) HasPendingPathTrial() bool {
	if c == nil {
		return false
	}
	for i := range c.agents {
		if c.agents[i].pathTrial.active {
			return true
		}
	}
	return false
}

// checkPathOutcome runs before the exchange challenge is consumed. A forged,
// out-of-order or mismatched outcome cannot erase the pending transaction.
func (c *Controller) checkPathOutcome(cfg *agentCfg, h wmproto.Header, o wmproto.PathOutcome) error {
	if o == (wmproto.PathOutcome{}) {
		return nil
	}
	p := &cfg.pathTrial
	if !c.pathDirectives {
		return ErrPathOutcome
	}
	if !p.active {
		// A terminal outcome is repeated until its Report is acknowledged.
		// Keep accepting that exact authenticated statement after an
		// independent readback resolved the slot; a changed ID/status is not
		// a new transaction.
		if p.agentBoot == h.Boot && p.outcome == o &&
			p.outcome.Status != wmproto.PathOutcomeAccepted &&
			h.Sequence > p.lastIssuedReportSeq {
			return nil
		}
		return ErrPathOutcome
	}
	if p.firstIssuedAt.IsZero() ||
		p.agentBoot != h.Boot || o.ID != p.directive.ID ||
		h.Sequence <= p.lastIssuedReportSeq {
		return ErrPathOutcome
	}
	switch o.Status {
	case wmproto.PathOutcomeAccepted:
		if o.ObservedBSSID != ([6]byte{}) && o.ObservedBSSID != p.fromBSSID {
			return ErrPathOutcome
		}
	case wmproto.PathOutcomeApplied:
		if o.ObservedBSSID != p.directive.TargetBSSID {
			return ErrPathOutcome
		}
	case wmproto.PathOutcomeRolledBack:
		if o.ObservedBSSID != p.fromBSSID {
			return ErrPathOutcome
		}
	case wmproto.PathOutcomeRejected:
		if o.ObservedBSSID != ([6]byte{}) && o.ObservedBSSID != p.fromBSSID {
			return ErrPathOutcome
		}
	default:
		return ErrPathOutcome
	}
	if p.outcome != (wmproto.PathOutcome{}) && p.outcome.Status != wmproto.PathOutcomeAccepted && p.outcome != o {
		return ErrPathOutcome
	}
	return nil
}

func (c *Controller) recordPathOutcome(cfg *agentCfg, o wmproto.PathOutcome, now time.Time) {
	if o == (wmproto.PathOutcome{}) {
		return
	}
	p := &cfg.pathTrial
	// Retransmitting a terminal outcome after a lost Ack describes the same
	// event. Keep the original time used to bind the parent readback.
	if p.outcome != o {
		p.outcome, p.outcomeAt = o, now
	}
}

// ResolvePathDirective frees the one-command slot only after a later,
// independent association readback agrees with a terminal outcome and the
// authenticated agent reports no active local trial. An Ack is never proof.
func (c *Controller) ResolvePathDirective(id wmproto.NodeID,
	observedBSSID [6]byte, observedAt, now time.Time) error {
	cfg := c.findAgent(id)
	n := c.find(id)
	if cfg == nil || n == nil || !cfg.pathTrial.active {
		return ErrPathNotReady
	}
	p := &cfg.pathTrial
	if p.firstIssuedAt.IsZero() || p.outcome == (wmproto.PathOutcome{}) ||
		p.outcome.Status == wmproto.PathOutcomeAccepted ||
		observedBSSID == ([6]byte{}) ||
		observedAt.IsZero() || !observedAt.After(p.firstIssuedAt) ||
		p.outcomeAt.IsZero() || !observedAt.After(p.outcomeAt) ||
		observedAt.After(now) || now.Sub(observedAt) > 3*time.Second ||
		n.Boot != p.agentBoot || n.LastReport.IsZero() ||
		!n.LastReport.After(p.firstIssuedAt) || n.LastReport.After(now) ||
		now.Sub(n.LastReport) > 3*time.Second ||
		n.LastReport.Before(p.outcomeAt) ||
		(n.PathOutcome != (wmproto.PathOutcome{}) && n.PathOutcome != p.outcome) ||
		!n.HasPathTelemetry ||
		!n.PathTelemetry.DirectiveState.Present || n.PathTelemetry.DirectiveState.TrialActive ||
		n.PathTelemetry.DirectiveState.HighestAcceptedID < p.directive.ID {
		return ErrPathNotReady
	}
	expected := p.outcome.ObservedBSSID
	if p.outcome.Status == wmproto.PathOutcomeRejected && expected == ([6]byte{}) {
		expected = p.fromBSSID
	}
	if observedBSSID != expected {
		return ErrPathNotReady
	}
	p.active = false
	return nil
}
