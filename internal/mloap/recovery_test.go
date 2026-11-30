package mloap

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

type recoveryFake struct {
	states      []RecoveryState
	calls       []string
	fallbackErr error
	ownerErr    error
	guard       *recoveryGuard
}
type recoveryGuard struct {
	calls *[]string
	armed bool
}

func (g *recoveryGuard) Verify() error {
	*g.calls = append(*g.calls, "guard-verify")
	if !g.armed {
		return ErrTrial
	}
	return nil
}
func (g *recoveryGuard) Disarm() error {
	*g.calls = append(*g.calls, "disarm")
	g.armed = false
	return nil
}
func (f *recoveryFake) VerifyOwner() error { f.calls = append(f.calls, "owner"); return f.ownerErr }
func (f *recoveryFake) VerifyFallback() error {
	f.calls = append(f.calls, "fallback")
	return f.fallbackErr
}
func (f *recoveryFake) ReadState() (RecoveryState, error) {
	f.calls = append(f.calls, "state")
	if len(f.states) == 0 {
		return RecoveryState{}, ErrTrial
	}
	s := f.states[0]
	if len(f.states) > 1 {
		f.states = f.states[1:]
	}
	return s, nil
}
func (f *recoveryFake) ArmEnableGuard() (Guard, error) {
	f.calls = append(f.calls, "arm")
	f.guard = &recoveryGuard{&f.calls, true}
	return f.guard, nil
}
func (f *recoveryFake) EnableMember(i int) error { f.calls = append(f.calls, "member"); return nil }
func (f *recoveryFake) DisableMLD() error        { f.calls = append(f.calls, "disable"); return nil }
func (f *recoveryFake) EnableMLD() error         { f.calls = append(f.calls, "enable"); return nil }

func TestRecoverMemberOwnedZeroClientFault(t *testing.T) {
	f := &recoveryFake{states: []RecoveryState{{MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{true, true}}, {MemberEnabled: [2]bool{true, true}}}}
	if err := RecoverMember(context.Background(), f, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	want := []string{"owner", "state", "fallback", "owner", "state", "arm", "guard-verify", "owner", "state", "fallback", "member", "guard-verify", "owner", "fallback", "state", "disable", "enable", "owner", "state", "disarm"}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("calls %v", f.calls)
	}
}
func TestRecoverMemberRefusesForeignClientAndUnownedAP(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    recoveryFake
	}{
		{"foreign", recoveryFake{states: []RecoveryState{{MemberEnabled: [2]bool{false, true}, Clients: 1, ForeignClients: 1}}}},
		{"unowned", recoveryFake{ownerErr: ErrTrial, states: []RecoveryState{{MemberEnabled: [2]bool{false, true}}}}},
		{"fallback", recoveryFake{fallbackErr: ErrTrial, states: []RecoveryState{{MemberEnabled: [2]bool{false, true}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := RecoverMember(context.Background(), &tc.f, 100*time.Millisecond)
			if err == nil {
				t.Fatal("accepted unsafe recovery")
			}
			for _, c := range tc.f.calls {
				if c == "arm" || c == "disable" || c == "enable" {
					t.Fatalf("mutated: %v", tc.f.calls)
				}
			}
		})
	}
}
func TestRecoverMemberGuardStaysArmedOnVerificationFailure(t *testing.T) {
	f := &recoveryFake{states: []RecoveryState{{MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{false, true}}}}
	if err := RecoverMember(context.Background(), f, 100*time.Millisecond); err == nil {
		t.Fatal("accepted failed verification")
	}
	if f.guard == nil || !f.guard.armed {
		t.Fatal("guard disarmed on failed reset")
	}
	for _, c := range f.calls {
		if c == "disarm" {
			t.Fatal("disarmed")
		}
	}
}

func TestRecoverMemberConcurrentSupervisorCannotActAfterLock(t *testing.T) {
	f := &recoveryFake{states: []RecoveryState{{MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{false, true}}, {MemberEnabled: [2]bool{true, true}}}}
	if err := RecoverMember(context.Background(), f, 100*time.Millisecond); err == nil {
		t.Fatal("accepted stale fault after lock")
	}
	if f.guard == nil || f.guard.armed {
		t.Fatal("stale guard not disarmed")
	}
	for _, c := range f.calls {
		if c == "member" || c == "disable" || c == "enable" {
			t.Fatalf("stale supervisor mutated AP: %v", f.calls)
		}
	}
}
func TestRecoverMemberTimeoutDoesNotMutate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	f := &recoveryFake{states: []RecoveryState{{MemberEnabled: [2]bool{true, true}}}}
	if !errors.Is(RecoverMember(ctx, f, 100*time.Millisecond), context.DeadlineExceeded) {
		t.Fatal("expected timeout")
	}
	for _, c := range f.calls {
		if c == "arm" || c == "disable" {
			t.Fatal("unexpected action")
		}
	}
}

type perMemberFake struct {
	state       RecoveryState
	commands    []string
	failures    map[string]bool
	ownerChecks int
	loseOwnerAt int
	stale       bool
}

func (f *perMemberFake) VerifyOwner() error {
	f.ownerChecks++
	if f.ownerChecks == f.loseOwnerAt {
		return ErrTrial
	}
	return nil
}
func (f *perMemberFake) ReadState() (RecoveryState, error) { return f.state, nil }
func (f *perMemberFake) ok(i int, cmd string) error {
	key := fmt.Sprintf("%d %s", i, cmd)
	f.commands = append(f.commands, key)
	if f.failures[key] {
		return ErrTrial
	}
	if !f.stale {
		f.state.MemberEnabled[i] = cmd == "ENABLE"
	}
	return nil
}

func TestPerMemberPartialDisableAndWatchRestore(t *testing.T) {
	// The receipt declares the high ID first. It goes down first, rises last.
	ids := [2]int{11, 3}
	f := &perMemberFake{state: RecoveryState{MemberEnabled: [2]bool{true, true}}, failures: map[string]bool{"1 DISABLE": true}}
	if err := setRecoveryMembers(f, ids, false); err == nil {
		t.Fatal("accepted partial disable")
	}
	if got := f.state.MemberEnabled; got != [2]bool{false, true} {
		t.Fatal(got)
	}
	if err := setRecoveryMembers(f, ids, true); err != nil {
		t.Fatal(err)
	}
	want := []string{"0 DISABLE", "1 DISABLE", "0 ENABLE"}
	if !reflect.DeepEqual(f.commands, want) {
		t.Fatalf("commands %v", f.commands)
	}
	f.commands = nil
	f.state.MemberEnabled = [2]bool{}
	f.failures = map[string]bool{"0 ENABLE": true}
	if err := setRecoveryMembers(f, ids, true); err == nil {
		t.Fatal("accepted partial enable")
	}
	f.failures = nil
	if err := setRecoveryMembers(f, ids, true); err != nil {
		t.Fatal(err)
	}
	want = []string{"1 ENABLE", "0 ENABLE", "0 ENABLE"}
	if !reflect.DeepEqual(f.commands, want) {
		t.Fatalf("commands %v", f.commands)
	}
}

func TestPerMemberStopsOnChangedIdentityOrStaleReadback(t *testing.T) {
	for _, f := range []*perMemberFake{
		{loseOwnerAt: 2}, {stale: true},
	} {
		f.state.MemberEnabled = [2]bool{true, true}
		if err := setRecoveryMembers(f, [2]int{3, 11}, false); err == nil {
			t.Fatal("accepted changed readback")
		}
		if !reflect.DeepEqual(f.commands, []string{"1 DISABLE"}) {
			t.Fatal(f.commands)
		}
	}
}
