//go:build linux

package mloap

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fakeHostapdSocket(t *testing.T, path string, reply func(string) string) <-chan string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	seen := make(chan string, 4)
	go func() {
		var buf [4096]byte
		for {
			n, peer, err := c.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := string(buf[:n])
			seen <- cmd
			_, _ = c.WriteToUnix([]byte(reply(cmd)), peer)
		}
	}()
	return seen
}

func writeFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixtureLink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func linuxFixture(t *testing.T) (*LinuxOps, Profile) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("requires root-owned manifest fixture")
	}
	p := testProfile()
	dir := t.TempDir()
	sysroot := filepath.Join(dir, "net")
	runroot := filepath.Join(dir, "run")
	if err := os.MkdirAll(runroot, 0700); err != nil {
		t.Fatal(err)
	}
	mld := "wmmld0"
	writeFixture(t, filepath.Join(sysroot, mld, "address"), macString(p.MLDAddress)+"\n")
	fixtureLink(t, filepath.Join(sysroot, mld, "master"), filepath.Join(sysroot, p.Bridge))
	m := OwnerManifest{BootID: readValue("/proc/sys/kernel/random/boot_id"), MLDInterface: mld,
		MLDAddress: p.MLDAddress, Bridge: p.Bridge}
	for i, l := range p.Links {
		phy := "phy" + strconv.Itoa(i+2)
		path := filepath.Join(sysroot, l.Interface)
		writeFixture(t, filepath.Join(path, "address"), macString(l.BSSID)+"\n")
		writeFixture(t, filepath.Join(path, "ifindex"), strconv.Itoa(i+40)+"\n")
		fixtureLink(t, filepath.Join(path, "master"), filepath.Join(sysroot, mld))
		fixtureLink(t, filepath.Join(path, "phy80211"), filepath.Join(sysroot, phy))
		if err := os.MkdirAll(filepath.Join(sysroot, l.Radio), 0700); err != nil {
			t.Fatal(err)
		}
		fixtureLink(t, filepath.Join(sysroot, l.Radio, "phy80211"), filepath.Join(sysroot, phy))
		m.Links = append(m.Links, OwnerLink{Link: l, IfIndex: i + 40, Phy: phy})
	}
	manifestPath := filepath.Join(dir, "owner.json")
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, manifestPath, string(b))
	o := &LinuxOps{ManifestPath: manifestPath, RunRoot: runroot, SysRoot: sysroot,
		GlobalSocket: filepath.Join(dir, "hostapd", "global"), Fallback: func() error { return nil },
		Command: func(name string, args ...string) ([]byte, error) {
			if name != "iw" || len(args) != 3 || args[0] != "dev" || args[2] != "info" {
				return nil, errors.New("unexpected command")
			}
			for _, l := range p.Links {
				if l.Interface == args[1] {
					return []byte("Interface " + l.Interface + "\n\tchannel " + strconv.Itoa(l.Channel) + " (5745 MHz), width: " + strconv.Itoa(l.WidthMHz) + " MHz, center1: 5775 MHz\n"), nil
				}
			}
			return nil, errors.New("unknown interface")
		}}
	return o, p
}

func TestLinuxOpsVerifyOwnedAndFailClosedOnDrift(t *testing.T) {
	o, p := linuxFixture(t)
	if err := o.VerifyOwned(p); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(o.SysRoot, p.Links[0].Interface, "ifindex"), "999\n")
	if err := o.VerifyOwned(p); err != ErrLinuxOwnership {
		t.Fatalf("changed VIF accepted: %v", err)
	}
}

func TestLinuxOpsHostapdControlUsesExactOwnedBSS(t *testing.T) {
	o, p := linuxFixture(t)
	if err := o.VerifyOwned(p); err != nil {
		t.Fatal(err)
	}
	configs, err := p.Render(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	staged, err := o.StagePrivate(configs)
	if err != nil {
		t.Fatal(err)
	}
	l := p.Links[0]
	global := fakeHostapdSocket(t, o.GlobalSocket, func(string) string { return "OK\n" })
	status := "state=ENABLED\nbssid=" + macString(l.BSSID) + "\nssid=" + p.SSID +
		"\nfreq=" + strconv.Itoa(linkFrequency(l)) + "\n"
	bss := fakeHostapdSocket(t, o.bssSocket(l), func(string) string { return status })
	if err := o.AddBSS(l, staged[l.Interface]); err != nil {
		t.Fatal(err)
	}
	if got := <-global; got != "ADD bss_config="+l.Interface+":"+staged[l.Interface] {
		t.Fatalf("unexpected ADD: %q", got)
	}
	if err := o.VerifyBSS(l); err != nil {
		t.Fatal(err)
	}
	if got := <-bss; got != "STATUS" {
		t.Fatalf("unexpected BSS request: %q", got)
	}
	if err := o.RemoveBSS(l); err != nil {
		t.Fatal(err)
	}
	if got := <-global; got != "REMOVE "+l.Interface {
		t.Fatalf("unexpected REMOVE: %q", got)
	}
	if err := os.Remove(o.bssSocket(l)); err != nil {
		t.Fatal(err)
	}
	if err := o.VerifyStopped(l); err != nil {
		t.Fatal(err)
	}
	if err := o.CleanStage(staged); err != nil {
		t.Fatal(err)
	}
}

func TestDetachedGuardRemovesOnlyOwnedBSSSockets(t *testing.T) {
	o, p := linuxFixture(t)
	if err := o.VerifyOwned(p); err != nil {
		t.Fatal(err)
	}
	configs, err := p.Render(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	staged, err := o.StagePrivate(configs)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range p.Links {
		writeFixture(t, o.bssSocket(l), "fake socket marker")
	}
	bin := filepath.Join(t.TempDir(), "wpa_cli")
	// The fake command removes only the named BSS socket, modeling hostapd
	// global REMOVE. It cannot touch VIFs or unrelated AP sockets.
	writeFixture(t, bin, "#!/bin/sh\n[ \"$1\" = -g ] && [ \"$3\" = raw ] && [ \"$4\" = REMOVE ] || exit 2\nbase=$(dirname \"$(dirname \"$2\")\")\nrm -f \"$base/hostapd-wifi1/$5\" \"$base/hostapd-wifi3/$5\"\n")
	if err := os.Chmod(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(bin)+":"+os.Getenv("PATH"))
	g, err := o.ArmRollback(p, []string{"wmml1", "wmml3"}, time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Verify(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(o.stagedDir, "active")); errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, l := range p.Links {
		if err := o.VerifyStopped(l); err != nil {
			t.Fatalf("guard left %s: %v", l.Interface, err)
		}
	}
	if _, err := os.Stat(filepath.Join(o.stagedDir, "active")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("guard did not clear active marker: %v", err)
	}
	if err := g.Disarm(); err != nil {
		t.Fatal(err)
	}
	if err := o.CleanStage(staged); err != nil {
		t.Fatal(err)
	}
}
