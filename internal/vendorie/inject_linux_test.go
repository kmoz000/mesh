//go:build linux

package vendorie

import (
	"errors"
	"testing"
	"time"
)

// fakeCommander records every hostapd command issued through it and can fail
// a chosen command to test short-circuit behaviour.
type fakeCommander struct {
	cmds     []string
	failOn   string
	failWith error
}

func (f *fakeCommander) RequestOK(cmd string, _ time.Duration) error {
	f.cmds = append(f.cmds, cmd)
	if f.failOn != "" && cmd == f.failOn {
		return f.failWith
	}
	return nil
}

func TestInjectCommandSequence(t *testing.T) {
	nid := [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0x11, 0x22, 0x33, 0x44}
	caps := Capabilities{Backhaul: true, SixGHz: true}
	f := &fakeCommander{}
	if err := Inject(f, RoleAgent, nid, caps); err != nil {
		t.Fatalf("Inject: %v", err)
	}
	if len(f.cmds) != 2 {
		t.Fatalf("got %d commands, want 2: %q", len(f.cmds), f.cmds)
	}
	want := "SET vendor_elements " + Hex(Build(RoleAgent, nid, caps))
	if f.cmds[0] != want {
		t.Fatalf("cmd[0] = %q, want %q", f.cmds[0], want)
	}
	if f.cmds[1] != "UPDATE_BEACON" {
		t.Fatalf("cmd[1] = %q, want UPDATE_BEACON", f.cmds[1])
	}
}

func TestInjectDocVectorCommand(t *testing.T) {
	f := &fakeCommander{}
	if err := Inject(f, RoleController, [8]byte{}, Capabilities{}); err != nil {
		t.Fatalf("Inject: %v", err)
	}
	want := "SET vendor_elements dd1103574d0101010000000000000000010000"
	if f.cmds[0] != want {
		t.Fatalf("cmd[0] = %q, want %q", f.cmds[0], want)
	}
}

func TestInjectSetFailureShortCircuits(t *testing.T) {
	boom := errors.New("boom")
	f := &fakeCommander{failWith: boom}
	f.failOn = "SET vendor_elements " + Hex(Build(RoleController, [8]byte{}, Capabilities{}))
	err := Inject(f, RoleController, [8]byte{}, Capabilities{})
	if !errors.Is(err, boom) {
		t.Fatalf("Inject error = %v, want %v", err, boom)
	}
	if len(f.cmds) != 1 {
		t.Fatalf("UPDATE_BEACON must not be sent after SET fails; got %q", f.cmds)
	}
}

func TestInjectUpdateBeaconFailurePropagates(t *testing.T) {
	boom := errors.New("beacon")
	f := &fakeCommander{failOn: "UPDATE_BEACON", failWith: boom}
	err := Inject(f, RoleController, [8]byte{}, Capabilities{})
	if !errors.Is(err, boom) {
		t.Fatalf("Inject error = %v, want %v", err, boom)
	}
	if len(f.cmds) != 2 {
		t.Fatalf("got %d commands, want 2: %q", len(f.cmds), f.cmds)
	}
}

func TestClearCommandSequence(t *testing.T) {
	f := &fakeCommander{}
	if err := Clear(f); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if len(f.cmds) != 2 {
		t.Fatalf("got %d commands, want 2: %q", len(f.cmds), f.cmds)
	}
	// hostapd parses "SET <name> <value>"; the trailing space yields an empty
	// value, which frees the stored vendor_elements.
	if f.cmds[0] != "SET vendor_elements " {
		t.Fatalf("cmd[0] = %q, want %q", f.cmds[0], "SET vendor_elements ")
	}
	if f.cmds[1] != "UPDATE_BEACON" {
		t.Fatalf("cmd[1] = %q, want UPDATE_BEACON", f.cmds[1])
	}
}

func TestClearSetFailureShortCircuits(t *testing.T) {
	boom := errors.New("boom")
	f := &fakeCommander{failOn: "SET vendor_elements ", failWith: boom}
	if err := Clear(f); !errors.Is(err, boom) {
		t.Fatalf("Clear error = %v, want %v", err, boom)
	}
	if len(f.cmds) != 1 {
		t.Fatalf("UPDATE_BEACON must not be sent after SET fails; got %q", f.cmds)
	}
}
