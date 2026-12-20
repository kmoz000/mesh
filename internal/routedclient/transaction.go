package routedclient

import (
	"context"
	"errors"
	"sync"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

var ErrTransaction = errors.New("routedclient: transaction lacks fresh independent proof or rollback guard")

// ProofSource reads the local kernel, DHCP authority, lease ownership and
// parent association independently of the authenticated controller command.
// The returned ClientRoute is also published in authenticated Reports.
type ProofSource interface {
	Read(time.Time) (Evidence, pathtelemetry.ClientRoute, error)
}

// RollbackGuard is a separate, bounded watchdog. It must withdraw the exact
// owned objects if this process dies or fails to renew before the deadline.
// A nil guard is never an acceptable production configuration.
type RollbackGuard interface {
	Arm(Plan, time.Duration) error
	Renew(Plan, time.Duration) error
	Disarm() error
}

// ServiceProbe checks source-bound traffic through both directions of the
// path. A successful route/firewall readback alone is not a committed path.
type ServiceProbe interface{ Bidirectional(Plan) error }

// RelayWorker is the off-packet-loop executor of authenticated directives.
// Constructing it is opt-in; no daemon currently constructs one by default.
// Run must be started before Queue can accept a directive.
type RelayWorker struct {
	manager  *Manager
	proof    ProofSource
	guard    RollbackGuard
	probe    ServiceProbe
	queue    chan wmproto.RouteDirective
	epoch    chan struct{}
	mu       sync.Mutex
	started  bool
	active   wmproto.RouteDirective
	deadline time.Time
	outcome  pathtelemetry.RouteOutcome
}

func NewRelayWorker(manager *Manager, proof ProofSource, guard RollbackGuard, probe ServiceProbe) (*RelayWorker, error) {
	if manager == nil || manager.role != Relay || proof == nil || guard == nil || probe == nil {
		return nil, ErrTransaction
	}
	return &RelayWorker{manager: manager, proof: proof, guard: guard, probe: probe,
		queue: make(chan wmproto.RouteDirective, 1), epoch: make(chan struct{}, 1)}, nil
}

// Start removes durable orphaned rules before accepting fresh controller work.
// A failed cleanup leaves the worker disabled.
func (w *RelayWorker) Start() error {
	if err := w.manager.Withdraw(); err != nil {
		return err
	}
	if err := w.guard.Disarm(); err != nil {
		return err
	}
	w.mu.Lock()
	w.started = true
	w.mu.Unlock()
	return nil
}

func (w *RelayWorker) Queue(d wmproto.RouteDirective) bool {
	w.mu.Lock()
	ready := w.started
	w.mu.Unlock()
	if !ready {
		return false
	}
	select {
	case w.queue <- d:
		return true
	default:
		return false
	}
}

func (w *RelayWorker) Snapshot() pathtelemetry.RouteOutcome {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.outcome
}

func (w *RelayWorker) ControllerEpochChanged() {
	w.mu.Lock()
	w.started = false
	w.mu.Unlock()
	// Run observes cancellation through an emergency signal even if its command
	// queue is full. This callback is on the packet loop and never does I/O.
	select {
	case w.epoch <- struct{}{}:
	default:
	}
}

func (w *RelayWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer func() { w.mu.Lock(); w.started = false; w.mu.Unlock() }()
	for {
		select {
		case <-ctx.Done():
			w.withdrawActive(time.Now())
			return
		case <-w.epoch:
			w.withdrawActive(time.Now())
			return
		case d := <-w.queue:
			w.process(d, time.Now())
		case now := <-ticker.C:
			w.monitor(now)
		}
	}
}

func (w *RelayWorker) process(d wmproto.RouteDirective, now time.Time) {
	w.mu.Lock()
	prior := w.active
	old := w.outcome
	w.mu.Unlock()
	if prior.ID != 0 && (prior.ID != d.ID || prior.PlanHash != d.PlanHash ||
		prior.DHCPGeneration != d.DHCPGeneration || prior.LeaseGeneration != d.LeaseGeneration) {
		w.reject(d, now)
		return
	}
	if old.Present && old.Phase == uint8(d.Phase) && old.Status != pathtelemetry.RouteRejected {
		// Repeated authenticated Ack is idempotent, including Commit.
		return
	}
	if d.Phase == wmproto.RouteWithdraw {
		if err := w.manager.Withdraw(); err != nil {
			w.reject(d, now)
			return
		}
		if err := w.guard.Disarm(); err != nil {
			w.reject(d, now)
			return
		}
		w.mu.Lock()
		w.active = wmproto.RouteDirective{}
		w.deadline = time.Time{}
		w.outcome = outcome(d, pathtelemetry.RouteWithdrawn)
		w.mu.Unlock()
		return
	}
	if d.Phase != wmproto.RoutePrepare && d.Phase != wmproto.RouteCommit {
		w.reject(d, now)
		return
	}
	e, r, err := w.proof.Read(now)
	if err != nil || !matchesDirective(r, d) {
		w.reject(d, now)
		return
	}
	plan, err := Build(now, w.manager.maxAge, e)
	if err != nil || plan.RelayClientLAN != d.ClientPrefix || plan.RelayGateway != d.ClientGateway ||
		plan.RelayClientIf != r.ClientIf || plan.RelayBackhaulIf != r.BackhaulIf ||
		e.RelayBackhaul != r.BackhaulIP {
		w.reject(d, now)
		return
	}
	if d.Phase == wmproto.RouteCommit && (old.Status != pathtelemetry.RoutePrepared || prior.ID != d.ID) {
		w.reject(d, now)
		return
	}
	ttl := time.Duration(d.TrialSeconds) * time.Second
	if d.Phase == wmproto.RoutePrepare {
		if err := w.guard.Arm(plan, ttl); err != nil {
			w.reject(d, now)
			return
		}
	} else if err := w.guard.Renew(plan, ttl); err != nil {
		w.reject(d, now)
		return
	}
	if err := w.manager.Reconcile(now, e); err != nil {
		w.reject(d, now)
		return
	}
	if d.Phase == wmproto.RouteCommit {
		if err := w.probe.Bidirectional(plan); err != nil {
			w.reject(d, now)
			return
		}
	}
	status := pathtelemetry.RoutePrepared
	if d.Phase == wmproto.RouteCommit {
		status = pathtelemetry.RouteCommitted
	}
	w.mu.Lock()
	w.active = d
	w.deadline = now.Add(ttl)
	w.outcome = outcome(d, status)
	w.mu.Unlock()
}

func (w *RelayWorker) monitor(now time.Time) {
	w.mu.Lock()
	d, deadline := w.active, w.deadline
	w.mu.Unlock()
	if d.ID == 0 {
		return
	}
	if !now.Before(deadline) {
		w.reject(d, now)
		return
	}
	e, r, err := w.proof.Read(now)
	if err != nil || !matchesDirective(r, d) {
		w.reject(d, now)
		return
	}
	plan, err := Build(now, w.manager.maxAge, e)
	if err != nil || plan.RelayClientLAN != d.ClientPrefix || w.guard.Renew(plan, deadline.Sub(now)) != nil ||
		w.manager.Reconcile(now, e) != nil {
		w.reject(d, now)
	}
}

func (w *RelayWorker) reject(d wmproto.RouteDirective, _ time.Time) {
	// On cleanup failure the watchdog remains armed and the durable intent
	// survives for startup retry. Never claim an absent path on failure.
	err := w.manager.Withdraw()
	if err == nil {
		err = w.guard.Disarm()
	}
	w.mu.Lock()
	if err == nil {
		w.active = wmproto.RouteDirective{}
		w.deadline = time.Time{}
	}
	w.outcome = outcome(d, pathtelemetry.RouteRejected)
	w.mu.Unlock()
}

func (w *RelayWorker) withdrawActive(now time.Time) {
	w.mu.Lock()
	d := w.active
	w.mu.Unlock()
	if d.ID != 0 {
		w.reject(d, now)
	}
}

func outcome(d wmproto.RouteDirective, status pathtelemetry.RouteOutcomeStatus) pathtelemetry.RouteOutcome {
	return pathtelemetry.RouteOutcome{Present: true, ID: d.ID, Phase: uint8(d.Phase), Status: status,
		PlanHash: d.PlanHash, DHCPGeneration: d.DHCPGeneration, LeaseGeneration: d.LeaseGeneration}
}

func matchesDirective(r pathtelemetry.ClientRoute, d wmproto.RouteDirective) bool {
	if !r.Present || r.AgeMS > 3000 || r.Flags != pathtelemetry.RequiredClientRouteFlags ||
		r.Prefix != d.ClientPrefix || r.Gateway != d.ClientGateway ||
		r.DHCPGeneration != d.DHCPGeneration || r.LeaseGeneration != d.LeaseGeneration {
		return false
	}
	hash, err := pathtelemetry.ClientRouteDigest(r)
	return err == nil && hash == d.PlanHash
}
