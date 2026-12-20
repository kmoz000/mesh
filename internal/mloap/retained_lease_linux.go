//go:build linux

package mloap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

type bridgeAttachReceipt struct {
	BootID                   string `json:"boot_id"`
	MLDInterface             string `json:"mld_interface"`
	MLDIfIndex               int    `json:"mld_ifindex"`
	MLDAddress               string `json:"mld_address"`
	Bridge                   string `json:"bridge"`
	PrivateBridgeIndex       int    `json:"private_bridge_ifindex,omitempty"`
	WatchdogPID              int    `json:"watchdog_pid"`
	WatchdogStartTicks       uint64 `json:"watchdog_start_ticks"`
	BackupWatchdogPID        int    `json:"backup_watchdog_pid"`
	BackupWatchdogStartTicks uint64 `json:"backup_watchdog_start_ticks"`
	DeadlineUptime           int64  `json:"deadline_uptime"`
}

func processStartTicks(pid int) (uint64, error) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	end := strings.LastIndex(string(b), ") ")
	if end < 0 {
		return 0, ErrLinuxOwnership
	}
	fields := strings.Fields(string(b[end+2:]))
	if len(fields) < 20 || fields[0] == "Z" {
		return 0, ErrLinuxOwnership
	}
	return strconv.ParseUint(fields[19], 10, 64)
}

func currentUptimeSeconds() (int64, error) {
	fields := strings.Fields(readValue("/proc/uptime"))
	if len(fields) == 0 {
		return 0, ErrLinuxOwnership
	}
	return strconv.ParseInt(strings.SplitN(fields[0], ".", 2)[0], 10, 64)
}

// verifyBridgeAttachReceipt makes a retained BSS lease depend on an active,
// same-boot local rollback guard, not just an observed bridge membership.
func verifyBridgeAttachReceipt(o *LinuxOps, p Profile, mld string, index int, boot string) error {
	return verifyBridgeAttachThrough(o, p, mld, index, boot, 0)
}

func verifyBridgeAttachThrough(o *LinuxOps, p Profile, mld string, index int, boot string, seconds int64) error {
	if o.BridgeAttachReceiptPath == "" || !filepath.IsAbs(o.BridgeAttachReceiptPath) {
		return ErrLinuxOwnership
	}
	b, err := privateRootFile(o.BridgeAttachReceiptPath, 1024)
	if err != nil {
		return err
	}
	var r bridgeAttachReceipt
	if json.Unmarshal(b, &r) != nil {
		return ErrLinuxOwnership
	}
	uptime, uptimeErr := currentUptimeSeconds()
	startTicks, startErr := processStartTicks(r.WatchdogPID)
	backupTicks, backupErr := processStartTicks(r.BackupWatchdogPID)
	if r.BootID != boot || r.MLDInterface != mld ||
		r.MLDIfIndex != index || r.MLDAddress != macString(p.MLDAddress) ||
		r.Bridge != p.Bridge || r.PrivateBridgeIndex != o.PrivateBridgeIndex || r.WatchdogPID <= 1 || r.BackupWatchdogPID <= 1 ||
		r.WatchdogPID == r.BackupWatchdogPID ||
		uptimeErr != nil || r.DeadlineUptime <= uptime+seconds || r.DeadlineUptime > uptime+181 ||
		startErr != nil || r.WatchdogStartTicks != startTicks ||
		readValue(filepath.Join(filepath.Dir(o.BridgeAttachReceiptPath), "ready1")) !=
			strconv.Itoa(r.WatchdogPID)+":"+strconv.FormatUint(r.WatchdogStartTicks, 10) ||
		backupErr != nil || r.BackupWatchdogStartTicks != backupTicks ||
		readValue(filepath.Join(filepath.Dir(o.BridgeAttachReceiptPath), "ready2")) !=
			strconv.Itoa(r.BackupWatchdogPID)+":"+strconv.FormatUint(r.BackupWatchdogStartTicks, 10) ||
		syscall.Kill(r.WatchdogPID, 0) != nil || syscall.Kill(r.BackupWatchdogPID, 0) != nil {
		return ErrLinuxOwnership
	}
	return nil
}

// AcquireRetainedBSSLease records an exact, current-boot snapshot of already
// present MLD netdevs for a BSS-only trial. It never creates, joins, downs or
// deletes a netdev. A retained lease cannot be passed as a creation receipt to
// ProvisionOwnerManifest. The caller must separately guard any bridge attach
// and must keep the fallback on a disjoint, live radio.
func AcquireRetainedBSSLease(o *LinuxOps, p Profile, mldInterface string) error {
	receipt, err := collectRetainedBSSLease(o, p, mldInterface)
	if err != nil {
		return err
	}
	return persistOwnerManifest(o, p, receipt)
}

func collectRetainedBSSLease(o *LinuxOps, p Profile, mldInterface string) (OwnerManifest, error) {
	if o == nil || o.Fallback == nil || p.Validate() != nil ||
		!validToken(mldInterface, 15) || o.ManifestPath == "" ||
		!filepath.IsAbs(o.ManifestPath) {
		return OwnerManifest{}, ErrLinuxOwnership
	}
	o.defaults()
	if err := o.VerifyFallback(); err != nil {
		return OwnerManifest{}, fmt.Errorf("mloap: retained lease fallback: %w", err)
	}
	boot := readValue("/proc/sys/kernel/random/boot_id")
	if boot == "" || mldInterface == p.Bridge {
		return OwnerManifest{}, ErrLinuxOwnership
	}
	parent := filepath.Join(o.SysRoot, mldInterface)
	if _, err := os.Lstat(parent); err != nil ||
		readValue(filepath.Join(parent, "address")) != macString(p.MLDAddress) ||
		linkBase(filepath.Join(parent, "master")) != p.Bridge {
		return OwnerManifest{}, ErrLinuxOwnership
	}
	parentIndex, err := positiveIndex(filepath.Join(parent, "ifindex"))
	if err != nil {
		return OwnerManifest{}, ErrLinuxOwnership
	}
	if err := verifyBridgeAttachReceipt(o, p, mldInterface, parentIndex, boot); err != nil {
		return OwnerManifest{}, fmt.Errorf("mloap: retained parent bridge guard: %w", err)
	}
	receipt := OwnerManifest{Scope: "retained_bss_only", BootID: boot,
		MLDInterface: mldInterface, MLDIfIndex: parentIndex,
		MLDAddress: p.MLDAddress, Bridge: p.Bridge, PrivateBridgeIndex: o.PrivateBridgeIndex}
	var commonMLDPhy string
	for _, link := range p.Links {
		if link.Interface == mldInterface || link.Interface == p.Bridge {
			return OwnerManifest{}, ErrLinuxOwnership
		}
		path := filepath.Join(o.SysRoot, link.Interface)
		phy := linkBase(filepath.Join(path, "phy80211"))
		group := readValue(filepath.Join(o.SysRoot, link.Radio, "mldphy_name"))
		if readValue(filepath.Join(path, "address")) != macString(link.BSSID) ||
			linkBase(filepath.Join(path, "master")) != mldInterface ||
			!validToken(phy, 15) || !validToken(group, 32) ||
			(commonMLDPhy != "" && group != commonMLDPhy) ||
			linkBase(filepath.Join(o.SysRoot, link.Radio, "phy80211")) != phy ||
			o.VerifyStopped(link) != nil || !interfaceAdminStateMatches(path, false) {
			return OwnerManifest{}, ErrLinuxOwnership
		}
		commonMLDPhy = group
		index, err := positiveIndex(filepath.Join(path, "ifindex"))
		if err != nil {
			return OwnerManifest{}, ErrLinuxOwnership
		}
		channel, width, center, err := o.observedChannel(link.Interface)
		if err != nil || channel != link.Channel || width != link.WidthMHz ||
			center != linkCenterFrequency(link) {
			return OwnerManifest{}, ErrLinuxOwnership
		}
		devInfo, err := o.command("iw", "dev", link.Interface, "info")
		if err != nil || !regexp.MustCompile(`(?m)^\s*type AP\s*$`).Match(devInfo) {
			return OwnerManifest{}, ErrLinuxOwnership
		}
		info, err := o.command("iw", "phy", phy, "info")
		if err != nil || !bandHasEHTAP(info, linkFrequency(link)) {
			return OwnerManifest{}, ErrLinuxOwnership
		}
		receipt.Links = append(receipt.Links, OwnerLink{Link: link, IfIndex: index, Phy: phy})
	}
	if err := o.VerifyFallback(); err != nil {
		return OwnerManifest{}, fmt.Errorf("mloap: retained lease fallback changed: %w", err)
	}
	return receipt, nil
}

func interfaceAdminStateMatches(path string, wantUp bool) bool {
	flags, err := strconv.ParseUint(readValue(filepath.Join(path, "flags")), 0, 32)
	return err == nil && (flags&syscall.IFF_UP != 0) == wantUp
}

func positiveIndex(path string) (int, error) {
	index, err := strconv.Atoi(readValue(path))
	if err != nil || index <= 0 {
		return 0, ErrLinuxOwnership
	}
	return index, nil
}
