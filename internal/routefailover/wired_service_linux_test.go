//go:build linux

package routefailover

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWiredPrimaryRejectsBridgedAndWirelessUnderlay(t *testing.T) {
	root := t.TempDir()
	nic := filepath.Join(root, "ethA")
	vlan := filepath.Join(root, "service")
	for _, p := range []string{filepath.Join(nic, "device"), vlan} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(nic, "type"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vlan, "uevent"), []byte("INTERFACE=service\nDEVTYPE=vlan\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(nic, filepath.Join(vlan, "lower_ethA")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"ethA", "service"} {
		if p, err := wiredParent(root, n); err != nil || p != "ethA" {
			t.Fatalf("%s: parent=%s error=%v", n, p, err)
		}
	}
	for _, p := range []string{filepath.Join(nic, "master"), filepath.Join(vlan, "master"), filepath.Join(nic, "phy80211")} {
		if err := os.Symlink("../unrelated", p); err != nil {
			t.Fatal(err)
		}
		if _, err := wiredParent(root, "service"); err == nil {
			t.Fatalf("accepted path with %s", p)
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(vlan, "uevent")); err != nil {
		t.Fatal(err)
	}
	if _, err := wiredParent(root, "service"); err == nil {
		t.Fatal("accepted an unidentified stacked device")
	}
}
