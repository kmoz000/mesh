//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

type noNeighbors struct{}

func (noNeighbors) Links([]wmproto.LinkRecord, time.Time) int { return 0 }

func TestAllowlistUniqueControlKeyExchange(t *testing.T) {
	network := wmproto.NetworkID{1, 2, 3, 4, 5, 6, 7, 8}
	controllerID := wmproto.NodeID{0xc0, 1}
	agentID := wmproto.NodeID{0xa0, 1}
	controlKey := bytes.Repeat([]byte{0x6b}, wmproto.KeySize)

	ctrl, err := controller.New(network, controllerID, bytes.NewReader(bytes.Repeat([]byte{1}, 128)))
	if err != nil {
		t.Fatal(err)
	}
	allowlist := filepath.Join(t.TempDir(), "agents.txt")
	line := "a0010000000000000000000000000000 1 " + fmt.Sprintf("%x", controlKey) + "\n"
	if err := os.WriteFile(allowlist, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadAgents(ctrl, allowlist); err != nil {
		t.Fatal(err)
	}
	ag, err := agent.New(agent.Config{
		Network: network, Self: agentID, Controller: controllerID, KeyID: 1,
		Key: controlKey, Neighbors: noNeighbors{},
		RNG: bytes.NewReader(bytes.Repeat([]byte{2}, 64)),
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	var query, report, ack [wmproto.MaxDatagram]byte
	an, err := ag.Announce(query[:], now)
	if err != nil {
		t.Fatal(err)
	}
	// An unproven boot is answered with a cookie probe; echoing it pins the boot.
	_, v, probe, err := ctrl.HandleInbound(query[:an], ack[:], now)
	if err != nil || v != wmproto.VerdictProbe || len(probe) == 0 {
		t.Fatalf("controller rejected the announce: verdict=%v err=%v", v, err)
	}
	if _, err := ag.HandleInbound(probe, report[:], now); err != nil {
		t.Fatalf("agent rejected the probe: %v", err)
	}
	an, _ = ag.Announce(query[:], now)
	if _, v, _, err := ctrl.HandleInbound(query[:an], ack[:], now); err != nil || v != wmproto.VerdictPinned {
		t.Fatalf("cookie echo: verdict=%v err=%v", v, err)
	}
	qn, err := ctrl.BuildPinned(agentID, query[:], now)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := ag.HandleInbound(query[:qn], report[:], now)
	if err != nil {
		t.Fatalf("agent rejected derived-key query: %v", err)
	}
	sender, verdict, reply, err := ctrl.HandleInbound(rep, ack[:], now)
	if err != nil || verdict != wmproto.VerdictFresh || sender != agentID || len(reply) == 0 {
		t.Fatalf("controller report exchange sender=%x verdict=%v ack=%d err=%v", sender, verdict, len(reply), err)
	}
}

// Rotating a control key means listing the replacement beside the old one for
// the same agent until the agent has been moved over.
func TestLoadAgentsAcceptsTwoKeysForRotation(t *testing.T) {
	ctrl, _ := controller.New(wmproto.NetworkID{1}, wmproto.NodeID{1}, bytes.NewReader(bytes.Repeat([]byte{1}, 128)))
	id := "a0010000000000000000000000000000"
	oldKey := fmt.Sprintf("%x", bytes.Repeat([]byte{0x6b}, wmproto.KeySize))
	newKey := fmt.Sprintf("%x", bytes.Repeat([]byte{0x6c}, wmproto.KeySize))
	allowlist := filepath.Join(t.TempDir(), "agents.txt")
	lines := id + " 1 " + oldKey + "\n" + id + " 2 " + newKey + "\n"
	if err := os.WriteFile(allowlist, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadAgents(ctrl, allowlist); err != nil {
		t.Fatalf("two key ids for one agent: %v", err)
	}
	if n := agentCount(ctrl); n != 1 {
		t.Fatalf("agents=%d want 1", n)
	}
	// Reusing a key id for the same agent is still a mistake.
	if err := os.WriteFile(allowlist, []byte(id+" 1 "+oldKey+"\n"+id+" 1 "+newKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctrl2, _ := controller.New(wmproto.NetworkID{1}, wmproto.NodeID{1}, bytes.NewReader(bytes.Repeat([]byte{1}, 128)))
	if err := loadAgents(ctrl2, allowlist); err == nil {
		t.Fatal("duplicate key id for one agent accepted")
	}
}

func TestLoadAgentsRejectsLegacyDerivedFormat(t *testing.T) {
	ctrl, _ := controller.New(wmproto.NetworkID{1}, wmproto.NodeID{1}, bytes.NewReader(bytes.Repeat([]byte{1}, 128)))
	allowlist := filepath.Join(t.TempDir(), "agents.txt")
	if err := os.WriteFile(allowlist, []byte("a0010000000000000000000000000000 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadAgents(ctrl, allowlist); err == nil {
		t.Fatal("legacy two-field allowlist accepted; unique control key is required")
	}
}

func TestSecretFilesRequireOwnerOnlyPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.key")
	if err := os.WriteFile(path, bytes.Repeat([]byte{0x22}, wmproto.KeySize), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKeyFile(path); err == nil {
		t.Fatal("group/world-readable control key accepted")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKeyFile(path); err != nil {
		t.Fatalf("0600 control key rejected: %v", err)
	}
}

func TestLoadAgentsRejectsDuplicateControlKeys(t *testing.T) {
	ctrl, _ := controller.New(wmproto.NetworkID{1}, wmproto.NodeID{1}, bytes.NewReader(bytes.Repeat([]byte{1}, 128)))
	keyHex := fmt.Sprintf("%x", bytes.Repeat([]byte{0x44}, wmproto.KeySize))
	contents := "a0010000000000000000000000000000 1 " + keyHex + "\n" +
		"a0020000000000000000000000000000 1 " + keyHex + "\n"
	allowlist := filepath.Join(t.TempDir(), "agents.txt")
	if err := os.WriteFile(allowlist, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadAgents(ctrl, allowlist); err == nil {
		t.Fatal("duplicate per-agent control key accepted")
	}
}
