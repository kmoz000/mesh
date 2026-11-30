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
	MemberEnabled       [2]bool
	ProtectedLeaf       [2]bool // recognized, authorized PMF leaf at each member
	KernelProtectedLeaf bool    // same associated, authorized PMF station in the kernel
	Clients             int
	ForeignClients      int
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

// RecoverMember preserves the original one-shot API.
func RecoverMember(ctx context.Context, c RecoveryControl, interval time.Duration) error {
	_, err := RecoverMemberAction(ctx, c, interval)
	return err
}

var errPartnerDropped = errors.New("second AP member dropped before recovery")

// RecoverMemberAction also handles both AP members going down together, but
// only after this supervisor observed the healthy owned pair with its leaf.
func RecoverMemberAction(ctx context.Context, c RecoveryControl, interval time.Duration) (string, error) {
	if ctx == nil || c == nil || interval < 100*time.Millisecond || interval > time.Second {
		return "", ErrTrial
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	established := false
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := c.VerifyOwner(); err != nil {
			return "", fmt.Errorf("owner: %w", err)
		}
		s, err := c.ReadState()
		if err != nil {
			return "", fmt.Errorf("state: %w", err)
		}
		if s.MemberEnabled == [2]bool{true, true} {
			established = protectedAssociation(s) == preservedProtectedPair
		} else if established || s.MemberEnabled != [2]bool{} {
			action, err := recoverObservedMembers(ctx, c, s)
			if !established || !errors.Is(err, errPartnerDropped) {
				return action, err
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

// A protected pair is an association observation. The leaf's independent
// forwarding check still decides whether its service route can return.
const (
	preservedProtectedPair   = "owned_mld_protected_pair_preserved"
	preservedProtectedMember = "owned_mld_single_protected_member_preserved"
)

func protectedAssociation(s RecoveryState) string {
	if s.MemberEnabled != [2]bool{true, true} || s.ForeignClients != 0 || !s.KernelProtectedLeaf {
		return ""
	}
	switch s.ProtectedLeaf {
	case [2]bool{true, true}:
		return preservedProtectedPair
	case [2]bool{}:
		return ""
	default:
		return preservedProtectedMember
	}
}

func finishRecovery(g Guard, action string) (string, error) {
	if err := g.Disarm(); err != nil {
		return "", err
	}
	return action, nil
}

func recoverObservedMembers(ctx context.Context, c RecoveryControl, s RecoveryState) (string, error) {
	if s.ForeignClients != 0 {
		return "", errors.New("AP recovery refuses foreign clients")
	}
	if err := c.VerifyFallback(); err != nil {
		return "", fmt.Errorf("fallback: %w", err)
	}
	// Recheck after the potentially slow forwarding probe. A foreign
	// client or owner can arrive between two independent observations.
	if err := c.VerifyOwner(); err != nil {
		return "", fmt.Errorf("owner recheck: %w", err)
	}
	freshBeforeGuard, err := c.ReadState()
	if action := protectedAssociation(freshBeforeGuard); err == nil && action != "" {
		return action, nil
	}
	if err == nil && freshBeforeGuard.ForeignClients == 0 && freshBeforeGuard.MemberEnabled == [2]bool{} && s.MemberEnabled != [2]bool{} {
		return "", errPartnerDropped
	}
	if err != nil || freshBeforeGuard.ForeignClients != 0 || freshBeforeGuard.MemberEnabled != s.MemberEnabled {
		return "", errors.New("AP recovery state changed before guard")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	g, err := c.ArmEnableGuard()
	if err != nil || g == nil {
		return "", fmt.Errorf("enable guard: %w", err)
	}
	// Before the first mutation a stale observation can safely disarm the
	// unused guard. After a mutation, leave it armed unless the pair is verified.
	abortBeforeMutation := func(err error) error { return errors.Join(err, g.Disarm()) }
	if err := c.VerifyFallback(); err != nil {
		return "", abortBeforeMutation(fmt.Errorf("fallback after lock: %w", err))
	}
	if err := c.VerifyOwner(); err != nil {
		return "", abortBeforeMutation(fmt.Errorf("owner after fallback: %w", err))
	}
	fresh, e := c.ReadState()
	if action := protectedAssociation(fresh); e == nil && action != "" {
		return finishRecovery(g, action)
	}
	if e != nil || fresh.MemberEnabled != s.MemberEnabled || fresh.ForeignClients != 0 {
		return "", abortBeforeMutation(errors.New("AP state changed while acquiring owner lock"))
	}
	if err := g.Verify(); err != nil {
		return "", abortBeforeMutation(fmt.Errorf("enable guard verification: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return "", abortBeforeMutation(err)
	}
	action := "owned_mld_members_enable_only_verified"
	if s.MemberEnabled != [2]bool{} {
		missing := 0
		if s.MemberEnabled[0] {
			missing = 1
		}
		if err := c.EnableMember(missing); err != nil {
			return "", fmt.Errorf("enable member %d: %w", missing, err)
		}
		if err := c.VerifyFallback(); err != nil {
			return "", fmt.Errorf("fallback before reset: %w", err)
		}
		if err := c.VerifyOwner(); err != nil {
			return "", fmt.Errorf("owner before reset: %w", err)
		}
		s, err = c.ReadState()
		if err != nil || !s.MemberEnabled[0] || !s.MemberEnabled[1] || s.ForeignClients != 0 {
			return "", errors.New("AP member/client state changed before reset")
		}
		if preserved := protectedAssociation(s); preserved != "" {
			return finishRecovery(g, preserved)
		}
		if err := g.Verify(); err != nil {
			return "", fmt.Errorf("enable guard before reset: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := c.DisableMLD(); err != nil {
			return "", fmt.Errorf("disable MLD: %w", err)
		}
		recoveryAfterDisableHook()
		action = "owned_mld_members_reset_verified"
	}
	if err := c.EnableMLD(); err != nil {
		return "", fmt.Errorf("enable MLD: %w", err)
	}
	if err := c.VerifyOwner(); err != nil {
		return "", fmt.Errorf("owner after reset: %w", err)
	}
	s, err = c.ReadState()
	if err != nil || !s.MemberEnabled[0] || !s.MemberEnabled[1] || s.ForeignClients != 0 {
		return "", errors.New("AP members not restored")
	}
	return finishRecovery(g, action)
}

type memberControls interface {
	VerifyOwner() error
	ReadState() (RecoveryState, error)
	ok(int, string) error
}

// The primary member (lowest advertised ID) goes down last and comes up first.
// A watchdog may enter with either member already enabled. Every readback
// includes per-socket identity and the kernel/hostapd station enumerations.
func setRecoveryMembers(c memberControls, ids [2]int, enable bool) error {
	first, second := 0, 1
	if (ids[0] < ids[1]) != enable {
		first, second = second, first
	}
	read := func() ([2]bool, error) {
		if err := c.VerifyOwner(); err != nil {
			return [2]bool{}, err
		}
		state, err := c.ReadState()
		if err != nil {
			return [2]bool{}, err
		}
		if state.ForeignClients != 0 {
			return [2]bool{}, errors.New("foreign station appeared during AP recovery")
		}
		return state.MemberEnabled, nil
	}
	seen, err := read()
	if err != nil {
		return err
	}
	cmd := "ENABLE"
	if !enable {
		if seen != [2]bool{true, true} {
			return errors.New("both members must be enabled before reset")
		}
		cmd = "DISABLE"
	}
	for _, i := range [2]int{first, second} {
		if seen[i] == enable {
			continue
		}
		if err := c.ok(i, cmd); err != nil {
			return fmt.Errorf("member %d %s: %w", ids[i], cmd, err)
		}
		seen[i] = enable
		after, err := read()
		if err != nil {
			return err
		}
		if after != seen {
			return fmt.Errorf("member %d %s readback changed", ids[i], cmd)
		}
	}
	return nil
}
