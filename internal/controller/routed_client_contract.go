package controller

import (
	"errors"
	"net/netip"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

var ErrRouteNotReady = errors.New("controller: routed-client transaction lacks fresh independent readiness")
var ErrRouteOutcome = errors.New("controller: routed-client outcome does not match issued command")

// RootRouteReadback must be assembled from local kernel, DHCP and authenticated
// parent readbacks, not from the relay's Report or desired configuration.
type RootRouteReadback struct {
	ObservedAt           time.Time
	Prefix               netip.Prefix
	RootDHCPExcludes     bool
	NoForeignReturnRoute bool
	BackhaulPeerVerified bool
	Forwarding           bool
	RootHalfPrepared     bool
}

type RouteWithdrawalReadback struct {
	ObservedAt            time.Time
	RootReturnRouteAbsent bool
	RelayRulesAbsent      bool
}

type routeTxnState struct {
	active              bool
	directive           wmproto.RouteDirective
	agentBoot           wmproto.BootID
	afterSeq            uint64
	queuedAt            time.Time
	lastIssuedReportSeq uint64
	outcome             pathtelemetry.RouteOutcome
	previousOutcome     pathtelemetry.RouteOutcome
	outcomeAt           time.Time
}

// EnableRouteDirectivesExperimental enables only authenticated command
// exchange. It never constructs a Linux route/firewall actuator.
func (c *Controller) EnableRouteDirectivesExperimental() { c.routeDirectives = true }

// ArmRouteDirective requires exact recent relay Report and independent root
// readbacks. Prepare, Commit and Withdraw share one transaction ID/digest.
// A separate hardware coordinator must verify both halves and traffic before
// calling this; no current daemon path calls it.
func (c *Controller) ArmRouteDirective(id wmproto.NodeID, boot wmproto.BootID, seq uint64,
	d wmproto.RouteDirective, root RootRouteReadback, now time.Time) error {
	if c == nil || !c.protocolV3 || !c.routeDirectives || c.claimStore == nil ||
		d.ID == 0 || d.PlanHash == ([16]byte{}) || d.TrialSeconds == 0 || d.TrialSeconds > 30 {
		return ErrRouteNotReady
	}
	if err := c.claimStoreCurrent(); err != nil {
		return ErrRouteNotReady
	}
	cfg := c.findAgent(id)
	n := c.find(id)
	if cfg == nil || n == nil || !cfg.havePinned || cfg.pinnedBoot != boot ||
		n.Boot != boot || n.Sequence != seq || !n.HasPathTelemetry ||
		n.LastReport.IsZero() || n.LastReport.After(now) || now.Sub(n.LastReport) > 3*time.Second ||
		cfg.pathTrial.active {
		return ErrRouteNotReady
	}
	if d.Phase != wmproto.RouteWithdraw {
		if !validRootRouteReadback(root, d, now) {
			return ErrRouteNotReady
		}
		r := n.PathTelemetry.ClientRoute
		i := c.claimIndex(id)
		if i < 0 || !c.claims.Claims[i].Active || c.claims.Claims[i].Route.Prefix != r.Prefix {
			return ErrRouteNotReady
		}
		if !r.Present || r.AgeMS > 3000 || r.Flags != pathtelemetry.RequiredClientRouteFlags ||
			r.Prefix != d.ClientPrefix || r.Gateway != d.ClientGateway ||
			r.DHCPGeneration != d.DHCPGeneration || r.LeaseGeneration != d.LeaseGeneration {
			return ErrRouteNotReady
		}
		digest, err := pathtelemetry.ClientRouteDigest(r)
		if err != nil || digest != d.PlanHash || c.checkClientRouteClaim(id, r) != nil {
			return ErrRouteNotReady
		}
	}
	p := &cfg.routeTxn
	switch d.Phase {
	case wmproto.RoutePrepare:
		if p.active || d.ID <= cfg.lastRouteID {
			return ErrRouteNotReady
		}
	case wmproto.RouteCommit:
		if !p.active || p.directive.ID != d.ID || p.directive.PlanHash != d.PlanHash ||
			p.outcome.Status != pathtelemetry.RoutePrepared || !root.RootHalfPrepared {
			return ErrRouteNotReady
		}
	case wmproto.RouteWithdraw:
		if !p.active || p.directive.ID != d.ID || p.directive.PlanHash != d.PlanHash ||
			p.directive.DHCPGeneration != d.DHCPGeneration ||
			p.directive.LeaseGeneration != d.LeaseGeneration {
			return ErrRouteNotReady
		}
	default:
		return ErrRouteNotReady
	}
	cfg.lastRouteID = d.ID
	previous := p.outcome
	*p = routeTxnState{active: true, directive: d, agentBoot: boot,
		previousOutcome: previous,
		afterSeq:        seq, queuedAt: now}
	return nil
}

func validRootRouteReadback(r RootRouteReadback, d wmproto.RouteDirective, now time.Time) bool {
	return !r.ObservedAt.IsZero() && !r.ObservedAt.After(now) && now.Sub(r.ObservedAt) <= 3*time.Second &&
		r.Prefix == d.ClientPrefix && r.RootDHCPExcludes && r.NoForeignReturnRoute &&
		r.BackhaulPeerVerified && r.Forwarding
}

func (c *Controller) checkRouteOutcome(cfg *agentCfg, h wmproto.Header, o pathtelemetry.RouteOutcome) error {
	if !o.Present {
		return nil
	}
	p := &cfg.routeTxn
	if p.previousOutcome.Present && o == p.previousOutcome {
		return nil // carried over until the new authenticated Ack is delivered
	}
	if !c.routeDirectives || !p.active || p.agentBoot != h.Boot ||
		h.Sequence <= p.lastIssuedReportSeq || p.lastIssuedReportSeq == 0 ||
		o.ID != p.directive.ID || o.Phase != uint8(p.directive.Phase) ||
		o.PlanHash != p.directive.PlanHash ||
		o.DHCPGeneration != p.directive.DHCPGeneration ||
		o.LeaseGeneration != p.directive.LeaseGeneration ||
		(p.outcome.Present && p.outcome != o &&
			!((p.outcome.Status == pathtelemetry.RoutePrepared || p.outcome.Status == pathtelemetry.RouteCommitted) &&
				o.Status == pathtelemetry.RouteRejected)) {
		return ErrRouteOutcome
	}
	return nil
}

func (c *Controller) recordRouteOutcome(cfg *agentCfg, o pathtelemetry.RouteOutcome, now time.Time) {
	if o.Present && o != cfg.routeTxn.previousOutcome {
		cfg.routeTxn.outcome, cfg.routeTxn.outcomeAt = o, now
	}
}

// ResolveRouteDirective frees the transaction slot only after a later,
// independent absence readback on both nodes. An authenticated Withdrawn or
// Rejected statement alone is insufficient to prove the data plane is clean.
func (c *Controller) ResolveRouteDirective(id wmproto.NodeID, proof RouteWithdrawalReadback, now time.Time) error {
	cfg := c.findAgent(id)
	n := c.find(id)
	if cfg == nil || n == nil || !cfg.routeTxn.active {
		return ErrRouteNotReady
	}
	p := &cfg.routeTxn
	if !p.outcome.Present ||
		(p.outcome.Status != pathtelemetry.RouteWithdrawn && p.outcome.Status != pathtelemetry.RouteRejected) ||
		p.outcomeAt.IsZero() || proof.ObservedAt.IsZero() ||
		!proof.ObservedAt.After(p.outcomeAt) || proof.ObservedAt.After(now) ||
		now.Sub(proof.ObservedAt) > 3*time.Second ||
		!proof.RootReturnRouteAbsent || !proof.RelayRulesAbsent ||
		n.Boot != p.agentBoot || n.LastReport.Before(p.outcomeAt) {
		return ErrRouteNotReady
	}
	p.active = false
	return nil
}
