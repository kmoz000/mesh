package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wantasticmesh/internal/nl80211"
)

const radioLease = leafStage + "/state/independent5"

func activeRadioLease(dir string) (string, error) {
	for _, state := range []string{"closing", "restored"} {
		if _, err := os.Lstat(filepath.Join(dir, state)); !os.IsNotExist(err) {
			return "", errors.New("shared radio policy lease is closing")
		}
	}
	active, err := privateValue(filepath.Join(dir, "active"))
	if err != nil {
		return "", fmt.Errorf("shared radio policy active receipt: %w", err)
	}
	owner, err := privateValue(filepath.Join(dir, "identity"))
	if err != nil || active != owner {
		return "", errors.New("shared radio policy ownership changed")
	}
	return active, nil
}

func policyMembers(owner, boot, apReady string, r receipt, interfaces []nl80211.Interface) ([]string, error) {
	f := strings.Fields(owner)
	if len(f) != 6 || f[0] != boot || f[3] != strconv.Itoa(r.iface.Wiphy) {
		return nil, errors.New("shared radio policy boot or PHY mismatch")
	}
	ready := map[string]string{}
	for _, line := range strings.Split(apReady, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || v == "" || ready[k] != "" {
			return nil, errors.New("invalid AP receipt")
		}
		ready[k] = v
	}
	names := []string{"ath1", f[4], r.iface.Name}
	if names[0] == names[1] || names[0] == names[2] || names[1] == names[2] || ready["five_ifname"] != names[1] {
		return nil, errors.New("shared radio policy AP mismatch")
	}
	indices := [3]string{f[1], f[5], strconv.Itoa(r.iface.Ifindex)}
	macs := [3]string{f[2], ready["five_bssid"], r.mac.String()}
	for i, name := range names {
		count := 0
		for _, it := range interfaces {
			if it.Name != name {
				continue
			}
			wantType := uint32(nl80211.InterfaceTypeAP)
			if i == 2 {
				wantType = nl80211.InterfaceTypeStation
			}
			if it.Ifindex <= 0 || strconv.Itoa(it.Ifindex) != indices[i] || !it.HaveMAC || net.HardwareAddr(it.MAC[:]).String() != macs[i] || it.Wiphy != r.iface.Wiphy || it.Type != wantType {
				return nil, fmt.Errorf("shared radio policy identity mismatch on %s", name)
			}
			count++
		}
		if count != 1 {
			return nil, fmt.Errorf("shared radio policy requires one current %s", name)
		}
	}
	return names, nil
}

// The driver stores this setting on the PHY. The leaf only observes its
// independent owner's lease; deleting the station never restores that bit.
func leafRadioPolicy(ctx context.Context, c *nl80211.Client, r receipt) error {
	driver, err := filepath.EvalSymlinks(fmt.Sprintf("/sys/class/ieee80211/phy%d/device/driver", r.iface.Wiphy))
	if err != nil {
		return err
	}
	if filepath.Base(driver) == "mac80211_hwsim" {
		if _, err := os.Lstat(radioLease); os.IsNotExist(err) {
			return nil
		}
	}
	identity, err := activeRadioLease(radioLease)
	if err != nil {
		return err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	check := func() ([]string, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ap, err := privateValue(leafStage + "/ready")
		if err != nil {
			return nil, err
		}
		all, err := c.Interfaces()
		if err != nil {
			return nil, err
		}
		return policyMembers(identity, strings.TrimSpace(string(boot)), ap, r, all)
	}
	names, err := check()
	if err != nil {
		return err
	}
	for _, name := range names {
		reply, err := run(ctx, "/usr/sbin/cfg80211tool.1", "-i", name, "-f", "/lib/wifi/qcacommands_vap.xml", "-h", "none", "--START_CMD", "--get_athnewind", "--RESPONSE", "--get_athnewind", "--END_CMD")
		if err != nil || strings.Join(strings.Fields(reply), " ") != name+" get_athnewind:1" {
			return fmt.Errorf("independent repeater mode unverified on %s", name)
		}
	}
	if _, err := check(); err != nil {
		return err
	}
	final, err := activeRadioLease(radioLease)
	if err != nil || final != identity {
		return errors.New("shared radio policy changed during verification")
	}
	return nil
}
