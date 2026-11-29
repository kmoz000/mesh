//go:build linux

package mloap

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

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
	receipt := OwnerManifest{Scope: "retained_bss_only", BootID: boot,
		MLDInterface: mldInterface, MLDIfIndex: parentIndex,
		MLDAddress: p.MLDAddress, Bridge: p.Bridge}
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
			o.VerifyStopped(link) != nil || !interfaceDown(path) {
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

func interfaceDown(path string) bool {
	flags, err := strconv.ParseUint(readValue(filepath.Join(path, "flags")), 0, 32)
	return err == nil && flags&1 == 0 // IFF_UP must be clear before BSS ADD.
}

func positiveIndex(path string) (int, error) {
	index, err := strconv.Atoi(readValue(path))
	if err != nil || index <= 0 {
		return 0, ErrLinuxOwnership
	}
	return index, nil
}
