//go:build linux

package mloap

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func retainedLeaseFixture(t *testing.T) (*LinuxOps, Profile) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("private root-owned bridge receipt requires root")
	}
	p := testProfile()
	root := t.TempDir()
	sys := filepath.Join(root, "net")
	mld := filepath.Join(sys, "wmmld0")
	writeFixture(t, filepath.Join(mld, "address"), macString(p.MLDAddress)+"\n")
	writeFixture(t, filepath.Join(mld, "ifindex"), "39\n")
	fixtureLink(t, filepath.Join(mld, "master"), filepath.Join(sys, p.Bridge))
	for i, l := range p.Links {
		phy := "phy" + strconv.Itoa(i+2)
		path := filepath.Join(sys, l.Interface)
		writeFixture(t, filepath.Join(path, "address"), macString(l.BSSID)+"\n")
		writeFixture(t, filepath.Join(path, "ifindex"), strconv.Itoa(i+40)+"\n")
		writeFixture(t, filepath.Join(path, "flags"), "0x1002\n")
		fixtureLink(t, filepath.Join(path, "master"), mld)
		fixtureLink(t, filepath.Join(path, "phy80211"), filepath.Join(sys, phy))
		writeFixture(t, filepath.Join(sys, l.Radio, "mldphy_name"), "mld-phy0\n")
		fixtureLink(t, filepath.Join(sys, l.Radio, "phy80211"), filepath.Join(sys, phy))
	}
	o := &LinuxOps{ManifestPath: filepath.Join(root, "lease.json"), SysRoot: sys,
		BridgeAttachReceiptPath: filepath.Join(root, "bridge.json"),
		GlobalSocket:            filepath.Join(root, "hostapd", "global"), Fallback: func() error { return nil },
		Command: func(name string, args ...string) ([]byte, error) {
			if name != "iw" || len(args) != 3 || args[2] != "info" {
				return nil, errors.New("unexpected command")
			}
			for i, l := range p.Links {
				phy := "phy" + strconv.Itoa(i+2)
				if args[0] == "phy" && args[1] == phy {
					return []byte("Band 1:\n\t* " + strconv.Itoa(linkFrequency(l)) + " MHz [1]\n\tEHT Iftypes: AP\n"), nil
				}
				if args[0] == "dev" && args[1] == l.Interface {
					return []byte("Interface " + l.Interface + "\n\ttype AP\n\tchannel " + strconv.Itoa(l.Channel) + " (" + strconv.Itoa(linkFrequency(l)) + " MHz), width: " + strconv.Itoa(l.WidthMHz) + " MHz, center1: " + strconv.Itoa(linkCenterFrequency(l)) + " MHz\n"), nil
				}
			}
			return nil, errors.New("unknown radio or VIF")
		}}
	startTicks, err := processStartTicks(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	uptime, err := currentUptimeSeconds()
	if err != nil {
		t.Fatal(err)
	}
	backup := exec.Command("sleep", "120")
	if err := backup.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backup.Process.Kill(); _ = backup.Wait() })
	backupTicks, err := processStartTicks(backup.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := json.Marshal(bridgeAttachReceipt{BootID: readValue("/proc/sys/kernel/random/boot_id"),
		MLDInterface: "wmmld0", MLDIfIndex: 39, MLDAddress: macString(p.MLDAddress),
		Bridge: p.Bridge, WatchdogPID: os.Getpid(), WatchdogStartTicks: startTicks,
		BackupWatchdogPID: backup.Process.Pid, BackupWatchdogStartTicks: backupTicks,
		DeadlineUptime: uptime + 90})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.BridgeAttachReceiptPath, bridge, 0600); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "ready1"), strconv.Itoa(os.Getpid())+":"+strconv.FormatUint(startTicks, 10)+"\n")
	writeFixture(t, filepath.Join(root, "ready2"), strconv.Itoa(backup.Process.Pid)+":"+strconv.FormatUint(backupTicks, 10)+"\n")
	return o, p
}

func TestRetainedBSSLeaseExactReadbackAndNoCreationClaim(t *testing.T) {
	o, p := retainedLeaseFixture(t)
	receipt, err := collectRetainedBSSLease(o, p, "wmmld0")
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Scope != "retained_bss_only" || receipt.MLDIfIndex != 39 ||
		len(receipt.Links) != len(p.Links) || receipt.BootID == "" {
		t.Fatalf("incomplete retained readback: %+v", receipt)
	}
	if err := ProvisionOwnerManifest(o, p, receipt); !errors.Is(err, ErrLinuxOwnership) {
		t.Fatalf("retained lease accepted as creation receipt: %v", err)
	}
	if _, err := os.Lstat(o.ManifestPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("collection mutated owner path: %v", err)
	}
}

func TestRetainedBSSLeaseRejectsIdentityCapabilityAndFallbackDrift(t *testing.T) {
	cases := []struct {
		name   string
		change func(*testing.T, *LinuxOps, Profile)
	}{
		{"wrong_ifindex", func(t *testing.T, o *LinuxOps, p Profile) {
			writeFixture(t, filepath.Join(o.SysRoot, p.Links[0].Interface, "ifindex"), "0\n")
		}},
		{"wrong_mac", func(t *testing.T, o *LinuxOps, p Profile) {
			writeFixture(t, filepath.Join(o.SysRoot, p.Links[0].Interface, "address"), "02:00:00:00:00:01\n")
		}},
		{"active_interface", func(t *testing.T, o *LinuxOps, p Profile) {
			writeFixture(t, filepath.Join(o.SysRoot, p.Links[0].Interface, "flags"), "0x1003\n")
		}},
		{"wrong_mld_phy", func(t *testing.T, o *LinuxOps, p Profile) {
			writeFixture(t, filepath.Join(o.SysRoot, p.Links[0].Radio, "mldphy_name"), "mld-phy9\n")
		}},
		{"wrong_bridge", func(t *testing.T, o *LinuxOps, _ Profile) {
			master := filepath.Join(o.SysRoot, "wmmld0", "master")
			if err := os.Remove(master); err != nil {
				t.Fatal(err)
			}
			fixtureLink(t, master, filepath.Join(o.SysRoot, "br-other"))
		}},
		{"missing_attach_receipt", func(t *testing.T, o *LinuxOps, _ Profile) {
			if err := os.Remove(o.BridgeAttachReceiptPath); err != nil {
				t.Fatal(err)
			}
		}},
		{"stale_attach_watchdog", func(t *testing.T, o *LinuxOps, _ Profile) {
			var r bridgeAttachReceipt
			b, _ := os.ReadFile(o.BridgeAttachReceiptPath)
			_ = json.Unmarshal(b, &r)
			r.WatchdogPID = 99999999
			b, _ = json.Marshal(r)
			writeFixture(t, o.BridgeAttachReceiptPath, string(b))
		}},
		{"reused_watchdog_pid", func(t *testing.T, o *LinuxOps, _ Profile) {
			var r bridgeAttachReceipt
			b, _ := os.ReadFile(o.BridgeAttachReceiptPath)
			_ = json.Unmarshal(b, &r)
			r.WatchdogStartTicks++
			b, _ = json.Marshal(r)
			writeFixture(t, o.BridgeAttachReceiptPath, string(b))
		}},
		{"missing_backup_watchdog", func(t *testing.T, o *LinuxOps, _ Profile) {
			if err := os.Remove(filepath.Join(filepath.Dir(o.BridgeAttachReceiptPath), "ready2")); err != nil {
				t.Fatal(err)
			}
		}},
		{"expired_attach_receipt", func(t *testing.T, o *LinuxOps, _ Profile) {
			var r bridgeAttachReceipt
			b, _ := os.ReadFile(o.BridgeAttachReceiptPath)
			_ = json.Unmarshal(b, &r)
			r.DeadlineUptime = 1
			b, _ = json.Marshal(r)
			writeFixture(t, o.BridgeAttachReceiptPath, string(b))
		}},
		{"wrong_attach_boot", func(t *testing.T, o *LinuxOps, _ Profile) {
			var r bridgeAttachReceipt
			b, _ := os.ReadFile(o.BridgeAttachReceiptPath)
			_ = json.Unmarshal(b, &r)
			r.BootID = "other-boot"
			b, _ = json.Marshal(r)
			writeFixture(t, o.BridgeAttachReceiptPath, string(b))
		}},
		{"active_bss", func(t *testing.T, o *LinuxOps, p Profile) { writeFixture(t, o.bssSocket(p.Links[0]), "foreign") }},
		{"fallback", func(_ *testing.T, o *LinuxOps, _ Profile) { o.Fallback = func() error { return errors.New("down") } }},
		{"missing_eht", func(_ *testing.T, o *LinuxOps, _ Profile) {
			o.Command = func(string, ...string) ([]byte, error) { return []byte("Band 1:\n\t* 5745 MHz [149]\n"), nil }
		}},
		{"managed_instead_of_ap", func(_ *testing.T, o *LinuxOps, _ Profile) {
			original := o.Command
			o.Command = func(name string, args ...string) ([]byte, error) {
				out, err := original(name, args...)
				if name == "iw" && len(args) == 3 && args[0] == "dev" {
					out = []byte(strings.Replace(string(out), "type AP", "type managed", 1))
				}
				return out, err
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o, p := retainedLeaseFixture(t)
			tc.change(t, o, p)
			if _, err := collectRetainedBSSLease(o, p, "wmmld0"); err == nil {
				t.Fatal("retained identity/capability drift accepted")
			}
		})
	}
}

func TestAcquireRetainedBSSLeaseDoesNotReplaceOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root for private owner manifest")
	}
	o, p := retainedLeaseFixture(t)
	if err := AcquireRetainedBSSLease(o, p, "wmmld0"); err != nil {
		t.Fatal(err)
	}
	var m OwnerManifest
	b, err := os.ReadFile(o.ManifestPath)
	if err != nil || json.Unmarshal(b, &m) != nil || m.Scope != "retained_bss_only" {
		t.Fatalf("bad retained manifest: %v %+v", err, m)
	}
	if err := o.VerifyCapabilities(p); err != nil {
		t.Fatal(err)
	}
	if err := AcquireRetainedBSSLease(o, p, "wmmld0"); !errors.Is(err, ErrLinuxOwnership) {
		t.Fatalf("owner manifest replaced: %v", err)
	}
	if strings.TrimSpace(readValue(filepath.Join(o.SysRoot, "wmmld0", "ifindex"))) != "39" {
		t.Fatal("retained VIF changed during lease")
	}
}

func TestRetainedBSSRepairRequiresStillLiveBridgeLease(t *testing.T) {
	o, p := retainedLeaseFixture(t)
	if err := AcquireRetainedBSSLease(o, p, "wmmld0"); err != nil {
		t.Fatal(err)
	}
	if err := o.VerifyOwned(p); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(filepath.Dir(o.BridgeAttachReceiptPath), "ready2")
	if err := os.Remove(ready); err != nil {
		t.Fatal(err)
	}
	if err := o.VerifyOwned(p); !errors.Is(err, ErrLinuxOwnership) {
		t.Fatalf("stale bridge guard allowed repair: %v", err)
	}
	if err := o.verifyInterfaces(p); err != nil {
		t.Fatalf("exact retained interfaces unavailable for teardown: %v", err)
	}
}
