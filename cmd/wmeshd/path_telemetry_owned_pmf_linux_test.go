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
