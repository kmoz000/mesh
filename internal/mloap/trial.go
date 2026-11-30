package mloap

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"
)

var ErrTrial = errors.New("mloap: guarded BSS trial failed")

// Guard must be a detached, router-local rollback process whose lifetime is
// independent of the daemon or the SSH session. Verify must prove it is armed
// before the first ADD and after each ADD. A production Ops implementation
// must keep staged configs until the guard has stopped or disarmed.
type Guard interface {
	Verify() error
	Disarm() error
}

// Ops is the device boundary. VerifyOwned must compare the current MLD/link
// VIFs, radios, BSSIDs, frequencies, widths and bridge ownership to Profile;
// it must refuse unowned VIFs. VerifyStopped refuses an already active BSS
// before arming. VerifyFallback must check
// actual forwarding on an independent known-good path. StagePrivate writes
// root-only 0600 configs in volatile storage and returns their paths.
type Ops interface {
	VerifyOwned(Profile) error
	VerifyFallback() error
	StagePrivate(map[string]string) (map[string]string, error)
	ArmRollback(Profile, []string, time.Time) (Guard, error)
	AddBSS(Link, string) error
	VerifyBSS(Link) error
	RemoveBSS(Link) error
	VerifyStopped(Link) error
	CleanStage(map[string]string) error
}

// Trial keeps only the BSSes it attempted to add. It never deletes an MLD
// parent or link VIF, even when an ADD fails after a partial hostapd change.
type Trial struct {
	profile   Profile
	ops       Ops
	guard     Guard
	staged    map[string]string
	links     []Link
	attempted []bool
	closed    bool
}

// Reconcile checks a running, guarded AP trial after a link fault. A missing
// BSS can be re-added only while another configured BSS is verified and the
// independent forwarding fallback is healthy. A status error with a BSS
// socket still present is ambiguous and is never treated as permission to ADD.
// If the last BSS disappears, or an ADD damages the survivor, stop the trial
// and leave the detached rollback guard armed if cleanup cannot finish.
// The caller must invoke this at a bounded cadence; this is not an RF/data
// forwarding proof and does not itself start a production supervisor.
func (t *Trial) Reconcile() (repaired bool, err error) {
	if t == nil || t.closed || t.guard == nil || t.ops == nil {
		return false, ErrTrial
	}
	if err := t.guard.Verify(); err != nil {
		return false, fmt.Errorf("%w: rollback guard: %v", ErrTrial, err)
	}
	if err := t.ops.VerifyOwned(t.profile); err != nil {
		return false, fmt.Errorf("%w: owned identity: %v", ErrTrial, err)
	}
	if err := t.ops.VerifyFallback(); err != nil {
		return false, fmt.Errorf("%w: independent fallback: %v", ErrTrial, err)
	}
	var missing []int
	var healthy int
	verified := make(map[string]bool, len(t.links))
	for i, l := range t.links {
		if err := t.ops.VerifyBSS(l); err == nil {
			healthy++
			verified[l.Interface] = true
			continue
		}
		if err := t.ops.VerifyStopped(l); err != nil {
			return false, fmt.Errorf("%w: ambiguous BSS %s: %v", ErrTrial, l.Interface, err)
		}
		missing = append(missing, i)
	}
	if healthy == 0 {
		return false, errors.Join(fmt.Errorf("%w: no surviving AP BSS", ErrTrial), t.Stop())
	}
	for _, i := range missing {
		l := t.links[i]
		if err := t.guard.Verify(); err != nil {
			return repaired, fmt.Errorf("%w: rollback guard before repair: %v", ErrTrial, err)
		}
		if err := t.ops.VerifyOwned(t.profile); err != nil {
			return repaired, fmt.Errorf("%w: identity before repair: %v", ErrTrial, err)
		}
		// A failed ADD may create a partial BSS. It was already attempted at
		// startup, so Stop will remove it along with the survivor.
		if err := t.ops.AddBSS(l, t.staged[l.Interface]); err != nil {
			return repaired, errors.Join(fmt.Errorf("%w: repair %s: %v", ErrTrial, l.Interface, err), t.Stop())
		}
		if err := t.ops.VerifyBSS(l); err != nil {
			return repaired, errors.Join(fmt.Errorf("%w: repaired BSS %s: %v", ErrTrial, l.Interface, err), t.Stop())
		}
		for _, survivor := range t.links {
			if !verified[survivor.Interface] {
				continue
			}
			if err := t.ops.VerifyBSS(survivor); err != nil {
				return repaired, errors.Join(fmt.Errorf("%w: survivor changed during repair: %v", ErrTrial, err), t.Stop())
			}
		}
		verified[l.Interface] = true
		repaired = true
	}
	for _, l := range t.links {
		if err := t.ops.VerifyBSS(l); err != nil {
			return repaired, errors.Join(fmt.Errorf("%w: survivor changed during repair: %v", ErrTrial, err), t.Stop())
		}
	}
	if err := t.ops.VerifyFallback(); err != nil {
		return repaired, errors.Join(fmt.Errorf("%w: fallback after repair: %v", ErrTrial, err), t.Stop())
	}
	return repaired, nil
}

// Supervise owns a started trial until the context expires, a link check
// fails, or an event cannot be reported. Reconcile and Stop run serially.
func (t *Trial) Supervise(ctx context.Context, interval time.Duration, onRepair func() error) (err error) {
	defer func() { err = errors.Join(err, t.Stop()) }()
	if t == nil || t.closed || ctx == nil || interval <= 0 {
		return ErrTrial
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if ctx.Err() != nil {
				return nil
			}
			repaired, err := t.Reconcile()
			if err != nil {
				return err
			}
			if repaired && onRepair != nil {
				if err := onRepair(); err != nil {
					return err
				}
			}
		}
	}
}

// Start arms independent rollback before the first hostapd ADD. A failure
// invokes the same reverse-order Stop path; if cleanup fails the guard stays
// armed and its staged configs remain available to its detached watcher.
func Start(p Profile, sae string, now time.Time, limit time.Duration, ops Ops) (*Trial, error) {
	if ops == nil || now.IsZero() || limit < 30*time.Second || limit > 3*time.Minute {
		return nil, ErrTrial
	}
	configs, err := p.Render(sae)
	if err != nil {
		return nil, err
	}
	if err := ops.VerifyOwned(p); err != nil {
		return nil, fmt.Errorf("%w: owned identity: %v", ErrTrial, err)
	}
	if err := ops.VerifyFallback(); err != nil {
		return nil, fmt.Errorf("%w: fallback: %v", ErrTrial, err)
	}
	for _, l := range p.Links {
		if err := ops.VerifyStopped(l); err != nil {
			return nil, fmt.Errorf("%w: existing BSS %s: %v", ErrTrial, l.Interface, err)
		}
	}
	staged, err := ops.StagePrivate(configs)
	if err != nil {
		if staged != nil {
			_ = ops.CleanStage(staged)
		}
		return nil, fmt.Errorf("%w: stage: %v", ErrTrial, err)
	}
	links := append([]Link(nil), p.Links...)
	sort.Slice(links, func(i, j int) bool { return links[i].ID < links[j].ID })
	order := make([]string, len(links))
	paths := make(map[string]bool, len(links))
	for i, l := range links {
		path := staged[l.Interface]
		if path == "" || !filepath.IsAbs(path) || paths[path] {
			_ = ops.CleanStage(staged)
			return nil, fmt.Errorf("%w: missing private config for %s", ErrTrial, l.Interface)
		}
		paths[path] = true
		order[i] = l.Interface
	}
	// A competing trial could have started after preflight. Staging has
	// now acquired the shared reservation, so verify vacancy again.
	for _, link := range links {
		if err := ops.VerifyStopped(link); err != nil {
			return nil, errors.Join(fmt.Errorf("%w: BSS no longer vacant: %v", ErrTrial, err), ops.CleanStage(staged))
		}
	}
	guard, err := ops.ArmRollback(p, order, now.Add(limit))
	if err != nil || guard == nil {
		if guard != nil {
			t := &Trial{profile: p, ops: ops, guard: guard, staged: staged,
				links: links, attempted: make([]bool, len(links))}
			stopErr := t.Stop()
			if stopErr != nil {
				return t, errors.Join(fmt.Errorf("%w: arm rollback: %v", ErrTrial, err), stopErr)
			}
			return nil, fmt.Errorf("%w: arm rollback: %v", ErrTrial, err)
		}
		_ = ops.CleanStage(staged)
		return nil, fmt.Errorf("%w: arm rollback: %v", ErrTrial, err)
	}
	t := &Trial{profile: p, ops: ops, guard: guard, staged: staged,
		links: links, attempted: make([]bool, len(links))}
	fail := func(stage string, cause error) (*Trial, error) {
		stopErr := t.Stop()
		if stopErr != nil {
			return t, errors.Join(fmt.Errorf("%w: %s: %v", ErrTrial, stage, cause), stopErr)
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrTrial, stage, cause)
	}
	if err := guard.Verify(); err != nil {
		return fail("guard not armed", err)
	}
	for i, l := range links {
		if err := ops.VerifyOwned(p); err != nil {
			return fail("identity changed", err)
		}
		t.attempted[i] = true // a failed ADD can still create a partial BSS
		if err := ops.AddBSS(l, staged[l.Interface]); err != nil {
			return fail("add "+l.Interface, err)
		}
		if err := ops.VerifyBSS(l); err != nil {
			return fail("verify "+l.Interface, err)
		}
		if err := ops.VerifyFallback(); err != nil {
			return fail("fallback after "+l.Interface, err)
		}
		if err := guard.Verify(); err != nil {
			return fail("guard after "+l.Interface, err)
		}
	}
	return t, nil
}

// Stop removes only attempted BSSes in reverse order and disarms the local
// guard only after every BSS is absent and fallback forwarding is healthy.
func (t *Trial) Stop() error {
	if t == nil || t.closed {
		return nil
	}
	var errs []error
	for i := len(t.links) - 1; i >= 0; i-- {
		if !t.attempted[i] {
			continue
		}
		l := t.links[i]
		if err := t.ops.RemoveBSS(l); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", l.Interface, err))
			continue
		}
		if err := t.ops.VerifyStopped(l); err != nil {
			errs = append(errs, fmt.Errorf("verify stopped %s: %w", l.Interface, err))
			continue
		}
		t.attempted[i] = false
	}
	if err := t.ops.VerifyFallback(); err != nil {
		errs = append(errs, fmt.Errorf("fallback after stop: %w", err))
	}
	if len(errs) != 0 {
		return errors.Join(errs...)
	}
	if err := t.guard.Disarm(); err != nil {
		return fmt.Errorf("disarm rollback: %w", err)
	}
	if err := t.ops.CleanStage(t.staged); err != nil {
		return fmt.Errorf("clean private configs: %w", err)
	}
	t.closed = true
	return nil
}
