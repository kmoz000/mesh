package routedclient

import (
	"errors"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// RootProofSource reads root route, DHCP and parent peer state locally. The
// relay's authenticated Report must never be used to fill these fields.
type RootProofSource interface {
	Read(time.Time) (Evidence, controller.RootRouteReadback, error)
}

// RouteController is the authenticated v3 command and durable claim ledger.
// The real Controller checks agent identity, boot, report sequence, report
// digest, unique prefix claim and fresh independent root readback.
type RouteController interface {
	ArmRouteDirective(wmproto.NodeID, wmproto.BootID, uint64, wmproto.RouteDirective, controller.RootRouteReadback, time.Time) error
	ResolveRouteDirective(wmproto.NodeID, controller.RouteWithdrawalReadback, time.Time) error
	Nodes([]controller.Node) int
}

type Coordinator struct {
	controller RouteController
	manager    *Manager
	proof      RootProofSource
	guard      RollbackGuard
	probe      ServiceProbe
	agent      wmproto.NodeID
	active     wmproto.RouteDirective
	phase      wmproto.RoutePhase
	deadline   time.Time
	started    bool
}

func NewCoordinator(c RouteController, m *Manager, proof RootProofSource, guard RollbackGuard,
	probe ServiceProbe, agent wmproto.NodeID) (*Coordinator, error) {
	if c == nil || m == nil || m.role != Root || proof == nil || guard == nil || probe == nil || agent == (wmproto.NodeID{}) {
		return nil, ErrTransaction
	}
	return &Coordinator{controller: c, manager: m, proof: proof, guard: guard, probe: probe, agent: agent}, nil
}

// Start fails closed on a previous process' durable root route intent.
func (c *Coordinator) Start() error {
	if err := c.manager.Withdraw(); err != nil {
		return err
	}
	if err := c.guard.Disarm(); err != nil {
		return err
	}
	c.started = true
	return nil
}

// Begin queues Prepare only after the controller admits the durable,
// authenticated relay claim and fresh independent root readback.
func (c *Coordinator) Begin(d wmproto.RouteDirective, now time.Time) error {
	if !c.started || c.active.ID != 0 || d.Phase != wmproto.RoutePrepare {
		return ErrTransaction
	}
	n, ok := c.node(now)
	if !ok {
		return ErrTransaction
	}
	e, r, err := c.proof.Read(now)
	if err != nil || !rootPlanMatches(c.manager, now, e, r, d) {
		return ErrTransaction
	}
	if err := c.controller.ArmRouteDirective(c.agent, n.Boot, n.Sequence, d, r, now); err != nil {
		return err
	}
	c.active, c.phase = d, wmproto.RoutePrepare
	c.deadline = now.Add(time.Duration(d.TrialSeconds) * time.Second)
	return nil
}

// Advance processes an authenticated relay Prepare or Commit outcome. Root
// mutation occurs only after Prepared and a fresh independent proof. Commit
// is issued only after the owned return route is read back. A successful
// Committed report is still followed by a source-bound bidirectional probe.
func (c *Coordinator) Advance(now time.Time) (bool, error) {
	if c.active.ID == 0 {
		return false, ErrTransaction
	}
	if !now.Before(c.deadline) {
		return false, c.abort(now, ErrTransaction)
	}
	n, ok := c.node(now)
	if !ok {
		return false, ErrTransaction
	}
	o := n.PathTelemetry.RouteOutcome
	if o.Present && o.ID == c.active.ID && o.PlanHash == c.active.PlanHash && o.Status == pathtelemetry.RouteRejected {
		return false, c.abort(now, ErrTransaction)
	}
	if !sameOutcomeIdentity(o, c.active) {
		return false, ErrTransaction
	}
	switch c.phase {
	case wmproto.RoutePrepare:
		if o.Phase != uint8(wmproto.RoutePrepare) || o.Status != pathtelemetry.RoutePrepared {
			return false, c.abort(now, ErrTransaction)
		}
		e, r, err := c.proof.Read(now)
		if err != nil || !rootPlanMatches(c.manager, now, e, r, c.active) {
			return false, c.abort(now, ErrTransaction)
		}
		plan, _ := Build(now, c.manager.maxAge, e)
		if err := c.guard.Arm(plan, time.Duration(c.active.TrialSeconds)*time.Second); err != nil {
			return false, c.abort(now, err)
		}
		if err := c.manager.Reconcile(now, e); err != nil {
			return false, c.abort(now, err)
		}
		// A second, independent kernel readback must see the newly installed
		// exact root half. A successful Add/State inside Manager is insufficient
		// to manufacture the controller's RootHalfPrepared proof.
		installedEvidence, installed, err := c.proof.Read(now)
		if err != nil || !rootPlanMatches(c.manager, now, installedEvidence, installed, c.active) || !installed.RootHalfPrepared {
			return false, c.abort(now, ErrTransaction)
		}
		commit := c.active
		commit.Phase = wmproto.RouteCommit
		if err := c.controller.ArmRouteDirective(c.agent, n.Boot, n.Sequence, commit, installed, now); err != nil {
			return false, c.abort(now, err)
		}
		c.active, c.phase = commit, wmproto.RouteCommit
		c.deadline = now.Add(time.Duration(commit.TrialSeconds) * time.Second)
		return false, nil
	case wmproto.RouteCommit:
		if o.Phase != uint8(wmproto.RouteCommit) || o.Status != pathtelemetry.RouteCommitted {
			return false, ErrTransaction
		}
		e, r, err := c.proof.Read(now)
		if err != nil || !rootPlanMatches(c.manager, now, e, r, c.active) {
			return false, c.abort(now, ErrTransaction)
		}
		plan, _ := Build(now, c.manager.maxAge, e)
		if err := c.manager.Reconcile(now, e); err != nil {
			return false, c.abort(now, err)
		}
		if err := c.probe.Bidirectional(plan); err != nil {
			return false, c.abort(now, err)
		}
		return true, nil
	default:
		return false, ErrTransaction
	}
}

// Monitor renews the independent watchdog only while fresh root evidence and
// exact owned route readback agree. Any drift withdraws local ownership.
func (c *Coordinator) Monitor(now time.Time) error {
	if c.active.ID == 0 {
		return nil
	}
	if c.phase == wmproto.RouteWithdraw {
		return nil
	}
	if !now.Before(c.deadline) {
		return c.abort(now, ErrTransaction)
	}
	if n, ok := c.node(now); !ok || !matchesDirective(n.PathTelemetry.ClientRoute, c.active) {
		return c.abort(now, ErrTransaction)
	}
	e, r, err := c.proof.Read(now)
	if err != nil || !rootPlanMatches(c.manager, now, e, r, c.active) {
		return c.abort(now, ErrTransaction)
	}
	if c.phase == wmproto.RoutePrepare {
		// Prepare has not yet received the relay's authenticated Prepared
		// outcome. Monitoring readiness must never install the root route.
		return nil
	}
	plan, _ := Build(now, c.manager.maxAge, e)
	if err := c.manager.Reconcile(now, e); err != nil {
		return c.abort(now, err)
	}
	if err := c.guard.Renew(plan, c.deadline.Sub(now)); err != nil {
		return c.abort(now, err)
	}
	return nil
}

// Withdraw queues the authenticated remote withdrawal and removes the root
// route regardless of whether the relay remains reachable. A caller must
// later supply independent absence proof to Resolve.
func (c *Coordinator) Withdraw(now time.Time) error {
	if c.active.ID == 0 {
		return ErrTransaction
	}
	d := c.active
	d.Phase = wmproto.RouteWithdraw
	n, ok := c.node(now)
	var remote error = ErrTransaction
	if ok {
		remote = c.controller.ArmRouteDirective(c.agent, n.Boot, n.Sequence, d, controller.RootRouteReadback{}, now)
	}
	local := c.withdrawLocal()
	if remote == nil {
		c.active, c.phase = d, wmproto.RouteWithdraw
		c.deadline = time.Time{}
	}
	return errors.Join(remote, local)
}

func (c *Coordinator) Resolve(proof controller.RouteWithdrawalReadback, now time.Time) error {
	if c.phase != wmproto.RouteWithdraw || c.active.ID == 0 {
		return ErrTransaction
	}
	if err := c.controller.ResolveRouteDirective(c.agent, proof, now); err != nil {
		return err
	}
	c.active, c.phase = wmproto.RouteDirective{}, 0
	c.deadline = time.Time{}
	return nil
}

func (c *Coordinator) withdrawLocal() error {
	err := c.manager.Withdraw()
	if err != nil {
		return err
	} // watchdog remains armed on incomplete cleanup
	return c.guard.Disarm()
}

func (c *Coordinator) abort(now time.Time, cause error) error {
	// Remote withdrawal may fail when the relay is unreachable. Local cleanup
	// still runs; the relay's independent deadline/watchdog is the fallback.
	return errors.Join(cause, c.Withdraw(now))
}

func (c *Coordinator) node(now time.Time) (controller.Node, bool) {
	var nodes [controller.MaxAgents]controller.Node
	for _, n := range nodes[:c.controller.Nodes(nodes[:])] {
		if n.ID == c.agent && n.HasPathTelemetry && !n.Stale && !n.TelemetryStale &&
			!n.LastReport.IsZero() && !n.LastReport.After(now) && now.Sub(n.LastReport) <= 3*time.Second {
			return n, true
		}
	}
	return controller.Node{}, false
}

func rootPlanMatches(m *Manager, now time.Time, e Evidence, r controller.RootRouteReadback, d wmproto.RouteDirective) bool {
	plan, err := Build(now, m.maxAge, e)
	return err == nil && plan.RootReturnPrefix == d.ClientPrefix && plan.RelayGateway == d.ClientGateway &&
		!r.ObservedAt.IsZero() && !r.ObservedAt.After(now) && now.Sub(r.ObservedAt) <= 3*time.Second &&
		r.Prefix == d.ClientPrefix && r.RootDHCPExcludes && r.NoForeignReturnRoute &&
		r.BackhaulPeerVerified && r.Forwarding
}

func sameOutcomeIdentity(o pathtelemetry.RouteOutcome, d wmproto.RouteDirective) bool {
	return o.Present && o.ID == d.ID && o.PlanHash == d.PlanHash &&
		o.DHCPGeneration == d.DHCPGeneration && o.LeaseGeneration == d.LeaseGeneration
}
