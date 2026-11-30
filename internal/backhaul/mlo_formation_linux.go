//go:build linux

package backhaul

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
)

// Kernel interface indices, not the configured names, identify the vdevs
// created during one formation. Retain the kernel master and wiphy as well.
type mloMemberReceipt struct {
	link          MLOLinkConfig
	index, parent int
}

func readMLOMember(parent string, link MLOLinkConfig) (mloMemberReceipt, error) {
	base := filepath.Join("/sys/class/net", link.IfName)
	ix, err := nlwifi.IfIndex(link.IfName)
	if err != nil {
		return mloMemberReceipt{}, err
	}
	master, err := os.Readlink(filepath.Join(base, "master"))
	if err != nil || filepath.Base(master) != parent {
		return mloMemberReceipt{}, fmt.Errorf("backhaul: MLD master mismatch for %s", link.IfName)
	}
	pix, err := nlwifi.IfIndex(parent)
	phy, phyErr := PhyNameOf(link.IfName)
	end, endErr := nlwifi.IfIndex(link.IfName)
	if err != nil || phyErr != nil || endErr != nil || ix != end || ix <= 0 || pix <= 0 || phy != link.PhyName {
		return mloMemberReceipt{}, fmt.Errorf("backhaul: MLO kernel identity changed for %s", link.IfName)
	}
	return mloMemberReceipt{link, ix, pix}, nil
}

type mloRequest func(string, time.Duration) (string, error)

func mloRegistered(request mloRequest, name string) (bool, error) {
	reply, err := request("INTERFACES", 2*time.Second)
	if err != nil {
		return false, err
	}
	// An empty reply is a valid empty inventory. Never interpret a failed
	// or truncated inventory as proof that a registration is absent.
	if len(reply) >= 4096 || strings.HasPrefix(reply, "FAIL") || strings.HasPrefix(reply, "UNKNOWN") {
		return false, errors.New("backhaul: unavailable supplicant inventory")
	}
	for _, line := range strings.Fields(reply) {
		if line == name {
			return true, nil
		}
	}
	return false, nil
}

// The per-formation token is written in network 0 of the fresh config. A
// timeout after ADD is ambiguous: the global supplicant may have adopted the
// vdev. Only the exact registration issued by this attempt may be removed.
func rollbackMLOFormation(receipts []mloMemberReceipt, token string, current func(MLOLinkConfig) (mloMemberReceipt, error),
	request mloRequest, remove func(int) error) error {
	var failure error
	for i := len(receipts) - 1; i >= 0; i-- {
		r := receipts[i]
		verify := func() bool {
			got, err := current(r.link)
			return err == nil && got == r
		}
		if !verify() {
			failure = errors.Join(failure, fmt.Errorf("backhaul: %s creation receipt changed", r.link.IfName))
			continue
		}
		active, err := mloRegistered(request, r.link.IfName)
		if err == nil && active {
			var value string
			pfx := "IFNAME=" + r.link.IfName + " "
			value, err = request(pfx+"LIST_NETWORKS", 2*time.Second)
			if err == nil && !onlyMLONetwork(value) {
				err = errors.New("backhaul: MLO formation profile inventory changed")
			}
			if err == nil {
				value, err = request(pfx+"GET_NETWORK 0 id_str", 2*time.Second)
			}
			if err == nil && (strings.TrimSpace(value) != qc(token) || !verify()) {
				err = errors.New("backhaul: MLO formation registration changed")
			}
			if err == nil {
				value, err = request("INTERFACE_REMOVE "+r.link.IfName, 3*time.Second)
				if err == nil && strings.TrimSpace(value) != "OK" {
					err = errors.New("backhaul: could not remove MLO formation registration")
				}
			}
			if err == nil {
				active, err = mloRegistered(request, r.link.IfName)
				if err == nil && active {
					err = errors.New("backhaul: MLO registration remains")
				}
			}
		}
		if err == nil && verify() {
			err = remove(r.index)
		} else if err == nil {
			err = errors.New("backhaul: MLO vdev changed before deletion")
		}
		failure = errors.Join(failure, err)
	}
	return failure
}

// CheckRecoveryMembers verifies the configured kernel and supplicant profiles
// before an automatic rejoin or fallback would deregister these names. A
// matching STATUS on one surviving member is enough for read-only adoption,
// but cannot establish authority over an unrelated or missing partner.
func (m *MLO) CheckRecoveryMembers() error {
	_, err := m.recoveryMembers(false)
	return err
}

func (m *MLO) recoveryMembers(allowAbsent bool) ([]mloMemberReceipt, error) {
	if m == nil || m.g == nil || len(m.cfg.Links) < 2 {
		return nil, errors.New("backhaul: detached MLO recovery")
	}
	var verified []mloMemberReceipt
	for _, link := range m.cfg.Links {
		if allowAbsent {
			if _, err := nlwifi.IfIndex(link.IfName); errors.Is(err, os.ErrNotExist) {
				if registered, err := mloRegistered(m.g.Request, link.IfName); err == nil && !registered {
					continue
				}
			}
		}
		r, err := readMLOMember(m.cfg.MLDIfName, link)
		if err != nil {
			return nil, err
		}
		if r != m.members[link.IfName] {
			return nil, errors.New("backhaul: MLO member differs from attached kernel identity")
		}
		if err := checkMLOProfile(m.g.Request, link.IfName, m.cfg.SSID); err != nil {
			return nil, err
		}
		now, err := readMLOMember(m.cfg.MLDIfName, link)
		if err != nil || now != r {
			return nil, errors.New("backhaul: MLO member changed during profile readback")
		}
		verified = append(verified, r)
	}
	return verified, nil
}

// ReleaseForFallback checks all surviving members before a manager-initiated
// teardown. An absent member cannot authorize removing a future namesake.
func (m *MLO) ReleaseForFallback() error {
	defer m.Detach()
	verified, err := m.recoveryMembers(true)
	if err != nil {
		return err
	}
	for _, member := range verified {
		name := member.link.IfName
		current, err := readMLOMember(m.cfg.MLDIfName, member.link)
		if err != nil || current != member {
			return fmt.Errorf("backhaul: %s changed before release", name)
		}
		if err := m.g.RequestOK("INTERFACE_REMOVE "+name, 3*time.Second); err != nil {
			return err
		}
		registered, err := mloRegistered(m.g.Request, name)
		if err != nil || registered {
			return fmt.Errorf("backhaul: %s deregistration unconfirmed", name)
		}
		current, err = readMLOMember(m.cfg.MLDIfName, member.link)
		if err != nil || current != member {
			return fmt.Errorf("backhaul: %s changed after deregistration", name)
		}
		if err := nl80211.DeleteInterface(member.index); err != nil {
			return err
		}
	}
	return nil
}

func onlyMLONetwork(list string) bool {
	lines := strings.Split(strings.TrimRight(list, "\r\n"), "\n")
	if len(lines) != 2 || strings.TrimSpace(lines[0]) != "network id / ssid / bssid / flags" {
		return false
	}
	fields := strings.Split(lines[1], "\t")
	return len(fields) == 4 && fields[0] == "0"
}

func checkMLOProfile(request mloRequest, name, ssid string) error {
	pfx := "IFNAME=" + name + " "
	list, err := request(pfx+"LIST_NETWORKS", 2*time.Second)
	if err != nil || !onlyMLONetwork(list) ||
		!listedUnpinnedProfile(list, "0", qc(ssid)) {
		return fmt.Errorf("backhaul: %s has no unique matching MLO profile", name)
	}
	fp, err := readParentProfile(request, pfx, "0")
	if err != nil || fp.SSID != qc(ssid) || fp.PMF != "2" || fp.KeyMgmt != "SAE" || fp.BSSID != "any" {
		return fmt.Errorf("backhaul: %s MLO security profile mismatch", name)
	}
	return nil
}
