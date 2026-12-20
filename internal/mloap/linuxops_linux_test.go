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
	writeFixture(t, filepath.Join(sysroot, mld, "ifindex"), "39\n")
	fixtureLink(t, filepath.Join(sysroot, mld, "master"), filepath.Join(sysroot, p.Bridge))
	m := OwnerManifest{BootID: readValue("/proc/sys/kernel/random/boot_id"), MLDInterface: mld, MLDIfIndex: 39,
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
		writeFixture(t, filepath.Join(sysroot, l.Radio, "mldphy_name"), "mld-phy0\n")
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
			if name == "iw" && len(args) == 3 && args[0] == "phy" && args[2] == "info" {
				for i, l := range p.Links {
					if args[1] == "phy"+strconv.Itoa(i+2) {
						return []byte("Band 1:\n\t* " + strconv.Itoa(linkFrequency(l)) + " MHz [1]\n\tEHT Iftypes: AP\n"), nil
					}
				}
				return nil, errors.New("unknown phy")
			}
			if name != "iw" || len(args) != 3 || args[0] != "dev" || args[2] != "info" {
				return nil, errors.New("unexpected command")
			}
			for _, l := range p.Links {
				if l.Interface == args[1] {
					return []byte("Interface " + l.Interface + "\n\tchannel " + strconv.Itoa(l.Channel) + " (" + strconv.Itoa(linkFrequency(l)) + " MHz), width: " + strconv.Itoa(l.WidthMHz) + " MHz, center1: " + strconv.Itoa(linkCenterFrequency(l)) + " MHz\n"), nil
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

func TestPreflightRequiresObservedCommonMLDAndEHT(t *testing.T) {
	o, p := linuxFixture(t)
	if err := o.VerifyCapabilities(p); err != nil {
		t.Fatal(err)
	}
	original := o.Command
	o.Command = func(name string, args ...string) ([]byte, error) {
		if name == "iw" && len(args) == 3 && args[0] == "phy" {
			return []byte("Band 1:\n\t* 5180 MHz [36]\n\tEHT Iftypes: AP\nBand 2:\n\t* 5745 MHz [149]\n"), nil
		}
		return original(name, args...)
	}
	if err := o.VerifyCapabilities(p); err != ErrLinuxOwnership {
		t.Fatalf("unproved EHT AP capability accepted: %v", err)
	}
	o.Command = original
	writeFixture(t, filepath.Join(o.SysRoot, p.Links[1].Radio, "mldphy_name"), "mld-phy1\n")
	if err := o.VerifyCapabilities(p); err != ErrLinuxOwnership {
		t.Fatalf("split MLD phy accepted: %v", err)
	}
}

func TestProvisionPlanNeverAdoptsRetainedVIFs(t *testing.T) {
	o, p := linuxFixture(t)
	plan, err := o.PlanVIFProvision(p, "wmmld0")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ready() || len(plan.Existing) != 3 {
		t.Fatalf("retained VIFs qualified: %+v", plan)
	}
	for _, name := range plan.Existing {
		if err := os.RemoveAll(filepath.Join(o.SysRoot, name)); err != nil {
			t.Fatal(err)
		}
	}
	plan, err = o.PlanVIFProvision(p, "wmmld0")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ready() || len(plan.Missing) != 3 || len(plan.Blockers) != 2 ||
		!strings.Contains(plan.Blockers[0], "parent creator") ||
		!strings.Contains(plan.Blockers[1], "deletion and rollback") {
		t.Fatalf("unproven AP parent creator qualified: %+v", plan)
	}
}

func TestProvisionOwnerManifestRequiresExactCreationReceipt(t *testing.T) {
	o, p := linuxFixture(t)
	b, err := os.ReadFile(o.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var receipt OwnerManifest
	if err := json.Unmarshal(b, &receipt); err != nil {
		t.Fatal(err)
	}
	o.ManifestPath = filepath.Join(filepath.Dir(o.ManifestPath), "owner-new.json")
	scratch := filepath.Join(filepath.Dir(o.ManifestPath), "scratch.json")
	writeFixture(t, scratch, string(b))
	probe := *o
	probe.ManifestPath = scratch
	if err := probe.VerifyOwned(p); err != nil {
		t.Fatalf("fixture receipt should verify before provisioning: %v", err)
	}
	bad := receipt
	bad.MLDIfIndex++
	if err := ProvisionOwnerManifest(o, p, bad); !errors.Is(err, ErrLinuxOwnership) {
		t.Fatalf("wrong creation receipt accepted: %v", err)
	}
	if _, err := os.Stat(o.ManifestPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bad manifest installed: %v", err)
	}
	if err := ProvisionOwnerManifest(o, p, receipt); err != nil {
		t.Fatal(err)
	}
	if err := o.VerifyOwned(p); err != nil {
		t.Fatal(err)
	}
	if err := ProvisionOwnerManifest(o, p, receipt); err != ErrLinuxOwnership {
		t.Fatalf("existing manifest replaced: %v", err)
	}
}

func TestFallbackProbeBindsStockAPRouteAndSource(t *testing.T) {
	o, _ := linuxFixture(t)
	fallback := FallbackProbe{Interface: "wmbh0", Radio: "wifi2", Bridge: "br-lan",
		BSSID: [6]byte{2, 3, 0x7f, 0x12, 0xdd, 0xdf}, FrequencyMHz: 6595,
		SourceIP: "10.98.98.1", PeerIP: "10.98.98.2", SysRoot: o.SysRoot,
		GlobalSocket: o.GlobalSocket}
	writeFixture(t, filepath.Join(o.SysRoot, fallback.Interface, "address"), macString(fallback.BSSID)+"\n")
	fixtureLink(t, filepath.Join(o.SysRoot, fallback.Interface, "master"), filepath.Join(o.SysRoot, fallback.Bridge))
	status := "state=ENABLED\nbssid=" + macString(fallback.BSSID) + "\nssid=wmesh-bh\nfreq=6595\n"
	fakeHostapdSocket(t, filepath.Join(filepath.Dir(filepath.Dir(o.GlobalSocket)), "hostapd-wifi2", "wmbh0"),
		func(string) string { return status })
	fallback.Command = func(name string, args ...string) ([]byte, error) {
		switch name {
		case "bridge":
			return []byte("02:00:00:00:00:01 dev " + fallback.Interface + " master br-lan\n"), nil
		case "ip":
			if len(args) > 1 && args[1] == "neigh" {
				return []byte("10.98.98.2 lladdr 02:00:00:00:00:01 REACHABLE\n"), nil
			}
			if len(args) >= 2 && args[1] == "addr" {
				return []byte("inet 10.98.98.1/30 scope global br-lan\n"), nil
			}
			return []byte("10.98.98.2 from 10.98.98.1 dev br-lan src 10.98.98.1\n"), nil
		case "ping":
			if len(args) != 7 || args[5] != fallback.SourceIP || args[6] != fallback.PeerIP {
				return nil, errors.New("unbound ping")
			}
			return []byte("1 received"), nil
		}
		return nil, errors.New("unexpected command")
	}
	if err := fallback.Verify(); err != nil {
		t.Fatal(err)
	}
	fallback.PeerIP = "10.98.98.3"
	if err := fallback.Verify(); err != ErrFallback {
		t.Fatalf("wrong peer accepted: %v", err)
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
	// Exercise the guard checks and the syscall lock at the hostapd boundary.
	if err := o.AddBSS(l, staged[l.Interface]); err == nil {
		t.Fatal("ADD succeeded without an armed guard")
	}
	pid := os.Getpid()
	ticks, err := processStartTicks(pid)
	if err != nil {
		t.Fatal(err)
	}
	o.guard = &localGuard{dir: o.stagedDir, pid: pid, startTicks: ticks, deadline: time.Now().Add(time.Minute)}
	for name, value := range map[string]string{"ready": strconv.Itoa(pid), "active": "1", "transition.lock": ""} {
		writeFixture(t, filepath.Join(o.stagedDir, name), value)
	}
	writeFixture(t, filepath.Join(o.stagedDir, "rolling-back"), "1")
	if err := o.AddBSS(l, staged[l.Interface]); err == nil {
		t.Fatal("ADD overlapped rollback")
	}
	if err := os.Remove(filepath.Join(o.stagedDir, "rolling-back")); err != nil {
		t.Fatal(err)
	}
	if err := o.AddBSS(l, staged[l.Interface]); err != nil {
		t.Fatal(err)
	}
	if got := <-global; got != "ADD bss_config="+l.Interface+":"+staged[l.Interface] {
		t.Fatalf("unexpected ADD: %q", got)
	}
	writeFixture(t, filepath.Join(o.SysRoot, l.Interface, "flags"), "0x1\n")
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
	if err := o.guard.Disarm(); err != nil {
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
	writeFixture(t, bin, "#!/bin/sh\nif [ \"$4\" = PING ]; then echo PONG; exit 0; fi\n[ \"$1\" = -g ] && [ \"$3\" = raw ] && [ \"$4\" = REMOVE ] || exit 2\nbase=$(dirname \"$(dirname \"$2\")\")\nrm -f \"$base/hostapd-wifi1/$5\" \"$base/hostapd-wifi3/$5\"\n")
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

func TestTrialReservationAndUnavailableAPChannel(t *testing.T) {
	o, _ := linuxFixture(t)
	for _, flag := range []string{"disabled", "no IR"} {
		if bandHasEHTAP([]byte("Band 1:\n * 5955 MHz [1] ("+flag+")\n EHT Iftypes: AP\n"), 5955) {
			t.Fatalf("unavailable AP channel accepted: %s", flag)
		}
	}
	other := *o
	first, err := o.StagePrivate(map[string]string{"wmml1": "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.StagePrivate(map[string]string{"wmml1": "fixture"}); err == nil {
		t.Fatal("two trials reserved the same BSSes")
	}
	if err := o.CleanStage(first); err != nil {
		t.Fatal(err)
	}
	second, err := other.StagePrivate(map[string]string{"wmml1": "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if err := other.CleanStage(second); err != nil {
		t.Fatal(err)
	}
}

func TestQSDKNestedEHTAPCapabilities(t *testing.T) {
	const h = "\t\tHE Iftypes: managed, AP\n"
	const mac = "\t\t\tEHT MAC Capabilities (0x00178f32):\n"
	const phy = "\t\t\tEHT PHY Capabilities: (0xe2ffdbe01877d83e00):\n"
	const freq = "\t\tFrequencies:\n\t\t\t* 5745 MHz [149] (30.0 dBm)\n"
	cases := []struct {
		name, caps string
		ok         bool
	}{
		{"QSDK", h + mac + phy + freq, true},
		{"upstream", "\t\tEHT Iftypes: managed, AP\n" + freq, true},
		{"station only", "\t\tHE Iftypes: managed\n" + mac + phy + freq, false},
		{"AP VLAN only", "\t\tHE Iftypes: AP/VLAN\n" + mac + phy + freq, false},
		{"HE only", h + freq, false},
		{"split records", h + mac + "\t\tHE Iftypes: managed\n" + phy + freq, false},
		{"outside section", h + mac + freq + phy, false},
		{"wrong band", h + mac + phy + "Band 4:\n" + freq, false},
		{"disabled", h + mac + phy + "\t\t* 5745 MHz [149] (disabled)\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := bandHasEHTAP([]byte("Band 2:\n"+c.caps), 5745); got != c.ok {
				t.Fatalf("got %v, want %v", got, c.ok)
			}
		})
	}
}

// The Nov 26 T2 wmml3 receipt records ENABLED for both samples. During the
// fault ip link showed BROADCAST,MULTICAST,SLAVE; after recovery it showed
// BROADCAST,MULTICAST,SLAVE,UP,LOWER_UP at the same ifindex and address.
func TestQSDKMemberAdminFault(t *testing.T) {
	o, _ := linuxFixture(t)
	l := Link{Interface: "wmml3", Radio: "wifi3", Band: "6g", Channel: 1, BSSID: [6]byte{0x02, 0x03, 0x7f, 0x12, 0x56, 0x57}}
	const status = "state=ENABLED\nbssid[0]=02:03:7f:12:56:57\nssid[0]=wmesh-mlo\nfreq=5955\n"
	bss := fakeHostapdSocket(t, o.bssSocket(l), func(string) string { return status })
	for _, tc := range []struct {
		name, flags string
		eligible    bool
	}{
		{"missing flags", "", false},
		{"malformed flags", "unavailable", false},
		{"member administratively down", "0x1802", false},
		{"member restored", "0x11803", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.flags != "" {
				writeFixture(t, filepath.Join(o.SysRoot, l.Interface, "flags"), tc.flags+"\n")
			}
			err := o.VerifyBSS(l)
			if (err == nil) != tc.eligible {
				t.Fatalf("VerifyBSS %v, eligible=%t", err, tc.eligible)
			}
			if got := <-bss; got != "STATUS" {
				t.Fatalf("unexpected hostapd command %q", got)
			}
			if !tc.eligible && o.VerifyStopped(l) == nil {
				t.Fatal("present BSS eligible for re-add")
			}
		})
	}
}
