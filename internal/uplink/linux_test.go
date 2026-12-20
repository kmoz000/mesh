//go:build linux

package uplink

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxOpsReadsCarrierAndBridgeMaster(t *testing.T) {
	root := t.TempDir()
	port := filepath.Join(root, "class/net/eth1")
	if err := os.MkdirAll(port, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(port, "carrier"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../br-lan", filepath.Join(port, "master")); err != nil {
		t.Fatal(err)
	}
	ops := LinuxOps{SysRoot: root}
	if carrier, err := ops.Carrier("eth1"); err != nil || !carrier {
		t.Fatalf("carrier=%v error=%v", carrier, err)
	}
	if master, err := ops.Master("eth1"); err != nil || master != "br-lan" {
		t.Fatalf("master=%q error=%v", master, err)
	}
	if carrier, err := ops.Carrier("missing"); !errors.Is(err, os.ErrNotExist) || carrier {
		t.Fatalf("missing carrier=%v error=%v", carrier, err)
	}
	if master, err := ops.Master("missing"); err != nil || master != "" {
		t.Fatalf("missing master=%q error=%v", master, err)
	}
}

func TestMissingWiredPortStopsSelectionBeforeBridgeChanges(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"eth1", "wmbhsta0"} {
		if err := os.MkdirAll(filepath.Join(root, "class/net", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// An existing interface without a carrier file is also an unknown state,
	// not evidence that the cable is down.
	ops := LinuxOps{SysRoot: root}
	m, err := New(Config{Bridge: "br-lan", Wired: "eth1", Mesh: "wmbhsta0"}, ops)
	if err != nil {
		t.Fatal(err)
	}
	selected, changed, err := m.Reconcile(true)
	if !errors.Is(err, os.ErrNotExist) || selected != "" || changed || m.initialized {
		t.Fatalf("selected=%q changed=%v initialized=%v error=%v", selected, changed, m.initialized, err)
	}
	if _, statErr := os.Lstat(filepath.Join(root, "class/net/wmbhsta0/master")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("mesh membership changed: %v", statErr)
	}
}

func TestPortAdminDownRequiresKernelFlags(t *testing.T) {
	dir := t.TempDir()
	if portAdminDown(dir) {
		t.Fatal("missing port flags accepted")
	}
	for _, tt := range []struct {
		flags string
		down  bool
	}{
		{"0x1002\n", true}, {"0x1003\n", false}, {"garbled", false}, {"", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, "flags"), []byte(tt.flags), 0600); err != nil {
			t.Fatal(err)
		}
		if got := portAdminDown(dir); got != tt.down {
			t.Errorf("flags=%q down=%v, want %v", tt.flags, got, tt.down)
		}
	}
}
