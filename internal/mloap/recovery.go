package mloap

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// RecoveryState is a read-only snapshot of an explicitly owned, two-member
// mesh AP. ForeignClients includes every station except the expected leaf.
type RecoveryState struct {
	MemberEnabled  [2]bool
	Clients        int
	ForeignClients int
}

// RecoveryControl deliberately has no operation for deleting a VIF, changing
// a radio, or selecting a client. EnableGuard must be independent of the
// supervisor process and must re-enable the AP MLD after a crash.
type RecoveryControl interface {
	VerifyOwner() error
	VerifyFallback() error
	ReadState() (RecoveryState, error)
	ArmEnableGuard() (Guard, error)
	EnableMember(int) error
	DisableMLD() error
	EnableMLD() error
}

// RecoverMember waits for one proven member fault and performs at most one
// whole-MLD reset. It is intended only for a dedicated mesh AP after the
// leaf has departed and an independent path has been proved. A normal leaf
// agent subsequently rejoins; this function never changes a leaf profile.
func RecoverMember(ctx context.Context, c RecoveryControl, interval time.Duration) error {
	if ctx == nil || c == nil || interval < 100*time.Millisecond || interval > time.Second {
		return ErrTrial
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if err := c.VerifyOwner(); err != nil {
			return fmt.Errorf("owner: %w", err)
		}
		s, err := c.ReadState()
		if err != nil {
			return fmt.Errorf("state: %w", err)
		}
		fault := s.MemberEnabled[0] != s.MemberEnabled[1]
		if fault {
			if s.ForeignClients != 0 {
				return errors.New("AP recovery refuses foreign clients")
			}
			if err := c.VerifyFallback(); err != nil {
				return fmt.Errorf("fallback: %w", err)
			}
			// Recheck after the potentially slow forwarding probe. A foreign
			// client or owner can arrive between two independent observations.
			if err := c.VerifyOwner(); err != nil {
				return fmt.Errorf("owner recheck: %w", err)
			}
			s, err = c.ReadState()
			if err != nil || s.ForeignClients != 0 || s.MemberEnabled[0] == s.MemberEnabled[1] {
				return errors.New("AP recovery state changed before guard")
			}
			g, err := c.ArmEnableGuard()
			if err != nil || g == nil {
				return fmt.Errorf("enable guard: %w", err)
			}
			// The guard remains armed on every failure, including partial
			// ENABLE. Only a fully verified reset may disarm it.
			if err := g.Verify(); err != nil {
				return fmt.Errorf("enable guard verification: %w", err)
			}
			abortBeforeMutation := func(err error) error { return errors.Join(err, g.Disarm()) }
			if err := c.VerifyOwner(); err != nil {
				return abortBeforeMutation(fmt.Errorf("owner after lock: %w", err))
			}
			fresh, e := c.ReadState()
			if e != nil || fresh.MemberEnabled != s.MemberEnabled || fresh.ForeignClients != 0 {
				return abortBeforeMutation(errors.New("AP state changed while acquiring owner lock"))
			}
			if err := c.VerifyFallback(); err != nil {
				return abortBeforeMutation(fmt.Errorf("fallback after lock: %w", err))
			}
			missing := 0
			if s.MemberEnabled[0] {
				missing = 1
			}
			if err := c.EnableMember(missing); err != nil {
				return fmt.Errorf("enable member %d: %w", missing, err)
			}
			if err := g.Verify(); err != nil {
				return fmt.Errorf("enable guard before reset: %w", err)
			}
			if err := c.VerifyOwner(); err != nil {
				return fmt.Errorf("owner before reset: %w", err)
			}
			if err := c.VerifyFallback(); err != nil {
				return fmt.Errorf("fallback before reset: %w", err)
			}
			s, err = c.ReadState()
			if err != nil || !s.MemberEnabled[0] || !s.MemberEnabled[1] || s.ForeignClients != 0 {
				return errors.New("AP member/client state changed before reset")
			}
			if err := c.DisableMLD(); err != nil {
				return fmt.Errorf("disable MLD: %w", err)
			}
			recoveryAfterDisableHook()
			if err := c.EnableMLD(); err != nil {
				return fmt.Errorf("enable MLD: %w", err)
			}
			if err := c.VerifyOwner(); err != nil {
				return fmt.Errorf("owner after reset: %w", err)
			}
			s, err = c.ReadState()
			if err != nil || !s.MemberEnabled[0] || !s.MemberEnabled[1] || s.ForeignClients != 0 {
				return errors.New("AP members not restored")
			}
			return g.Disarm()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
