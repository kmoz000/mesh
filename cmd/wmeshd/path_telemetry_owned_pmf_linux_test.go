//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOwnedAPConfigBindingAndStaleness(t *testing.T) {
	runRoot, netRoot := filepath.Join(t.TempDir(), "run"), filepath.Join(t.TempDir(), "net")
	if err := os.MkdirAll(filepath.Join(runRoot, "wmeshd-root-ap"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runRoot, "hostapd-wifi2"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(netRoot, "wmbh0"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/sys/devices/phy2", filepath.Join(netRoot, "wmbh0", "phy80211")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(runRoot, "wmeshd-root-ap")
	configPath := filepath.Join(dir, "hostapd.conf")
	config := "interface=wmbh0\nctrl_interface=" + filepath.Join(runRoot, "hostapd-wifi2") + "\nssid=wmesh-bh\nchannel=129\nop_class=137\nieee80211w=2\nsae_password=secret\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "owner"), []byte("phy2:wmbh0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(runRoot, "hostapd-wifi2", "wmbh0")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	uid := uint32(syscall.Getuid())
	if got, err := readOwnedAPConfig("wmbh0", socket, runRoot, netRoot, uid); err != nil || got != config {
		t.Fatalf("owned config rejected: err=%v", err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(configPath, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnedAPConfig("wmbh0", socket, runRoot, netRoot, uid); err != errOwnedAPConfig {
		t.Fatalf("stale config accepted: %v", err)
	}
	if err := os.Chtimes(configPath, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(netRoot, "wmbh0", "phy80211")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/sys/devices/phy1", filepath.Join(netRoot, "wmbh0", "phy80211")); err != nil {
		t.Fatal(err)
	}
	if _, err := readOwnedAPConfig("wmbh0", socket, runRoot, netRoot, uid); err != errOwnedAPConfig {
		t.Fatalf("foreign phy accepted: %v", err)
	}
}

func TestNumericAPOwner(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "wmeshd-root-ap-ath4")
	control := filepath.Join(root, "hostapd-phy2")
	live := filepath.Join(root, "ath4")
	for _, d := range []string{dir, control, live} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/sys/devices/phy2", filepath.Join(live, "phy80211")); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(dir, "ifindex")
	config := filepath.Join(dir, "hostapd.conf")
	write(filepath.Join(dir, "owner"), "phy2:ath4")
	write(filepath.Join(live, "ifindex"), "113")
	write(config, "interface=ath4\nctrl_interface="+control)
	socket := filepath.Join(control, "ath4")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	check := func(want bool) {
		t.Helper()
		_, err := readOwnedAPConfig("ath4", socket, root, root, uint32(syscall.Getuid()))
		if (err == nil) != want {
			t.Fatalf("expected trusted=%v; err=%v", want, err)
		}
	}
	check(false) // a vendor-created interface has no creation receipt
	write(receipt, "113")
	check(false) // hostapd and the QSDK role have yet to pass readback
	write(filepath.Join(dir, "qsdk-ready"), "112")
	check(false)
	write(filepath.Join(dir, "qsdk-ready"), "113")
	check(true)
	write(filepath.Join(live, "ifindex"), "114")
	check(false) // same name and PHY, different kernel interface
	write(filepath.Join(live, "ifindex"), "113")
	write(config, "interface=ath4\nctrl_interface="+control+"-stale")
	check(false)
	write(config, "interface=ath4\nctrl_interface="+control+"\ninterface=ath5")
	check(false)
	write(config, "interface=ath4\nctrl_interface="+control)
	if err := os.Chmod(receipt, 0644); err != nil {
		t.Fatal(err)
	}
	check(false)
}
