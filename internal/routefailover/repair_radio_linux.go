//go:build linux

package routefailover

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// verifyRepairRadios checks hardware ownership before mutating a primary station.
// A QSDK MLD wiphy represents a group of radios, including currently idle members.
func verifyRepairRadios(primary, standby string) error {
	return verifyRepairRadiosAt("/sys/class", primary, standby)
}

type repairWiphy struct {
	name   string
	index  uint64
	device string // resolved physical parent; empty for a QSDK virtual MLD wiphy
}

func repairWiphyFor(class, iface string) (repairWiphy, error) {
	if !interfaceName.MatchString(iface) || iface == "." || iface == ".." {
		return repairWiphy{}, fmt.Errorf("invalid repair interface %q", iface)
	}
	base := filepath.Join(class, "net", iface, "phy80211")
	b, err := os.ReadFile(filepath.Join(base, "name"))
	if err != nil {
		return repairWiphy{}, err
	}
	name := strings.TrimSpace(string(b))
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, "/") {
		return repairWiphy{}, fmt.Errorf("invalid wiphy for %s", iface)
	}
	b, err = os.ReadFile(filepath.Join(base, "index"))
	if err != nil {
		return repairWiphy{}, err
	}
	index, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
	if err != nil {
		return repairWiphy{}, err
	}
	wiphy := filepath.Join(class, "ieee80211", name)
	classIndex, err := os.ReadFile(filepath.Join(wiphy, "index"))
	if err != nil || strings.TrimSpace(string(classIndex)) != strings.TrimSpace(string(b)) {
		return repairWiphy{}, fmt.Errorf("wiphy identity changed for %s", iface)
	}
	device, err := filepath.EvalSymlinks(filepath.Join(wiphy, "device"))
	if err != nil && !os.IsNotExist(err) {
		return repairWiphy{}, err
	}
	return repairWiphy{name, index, device}, nil
}

func verifyRepairRadiosAt(class, primary, standby string) error {
	p, err := repairWiphyFor(class, primary)
	if err != nil {
		return err
	}
	s, err := repairWiphyFor(class, standby)
	if err != nil {
		return err
	}
	if p.index == s.index || p.name == s.name || s.device == "" || p.device == s.device || strings.HasPrefix(s.name, "mld-phy") {
		return fmt.Errorf("repair cannot establish distinct physical radios for %s and %s", primary, standby)
	}

	// mldphy_name is on the radio netdev (e.g. wifi2), not the station VAP.
	// A present empty attribute explicitly identifies a standalone QSDK radio.
	net := filepath.Join(class, "net")
	interfaces, err := os.ReadDir(net)
	if err != nil {
		return err
	}
	groupObserved := false
	standbyGroup := ""
	standbyKnown := false
	for _, iface := range interfaces {
		radio := filepath.Join(net, iface.Name())
		b, err := os.ReadFile(filepath.Join(radio, "mldphy_name"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		group := strings.TrimSpace(string(b))
		b, err = os.ReadFile(filepath.Join(radio, "phy80211", "name"))
		if err != nil {
			return err
		}
		member := strings.TrimSpace(string(b))
		if member == "" || (group != "" && (!fs.ValidPath(group) || group == "." || strings.Contains(group, "/") || member == group)) {
			return fmt.Errorf("invalid MLD radio membership on %s", iface.Name())
		}
		if group == s.name {
			return fmt.Errorf("standby %s is itself an aggregate wiphy", standby)
		}
		if group == p.name {
			memberPHY, err := repairWiphyFor(class, iface.Name())
			if err != nil {
				return err
			}
			if memberPHY.device == "" || memberPHY.index == s.index || memberPHY.device == s.device {
				return fmt.Errorf("primary MLD member %s cannot be isolated from standby %s", iface.Name(), standby)
			}
			groupObserved = true
		}
		if member == s.name {
			if standbyKnown && group != standbyGroup {
				return fmt.Errorf("conflicting MLD memberships for standby %s", standby)
			}
			standbyGroup, standbyKnown = group, true
		}
	}

	if !groupObserved && p.device != "" && !strings.HasPrefix(p.name, "mld-phy") {
		return nil // Ordinary independent wiphys, including mac80211_hwsim.
	}
	if !groupObserved || !standbyKnown || standbyGroup == p.name {
		return fmt.Errorf("standby %s is affiliated with primary %s or membership is unproven", standby, primary)
	}
	if standbyGroup != "" {
		if info, err := os.Stat(filepath.Join(class, "ieee80211", standbyGroup)); err != nil || !info.IsDir() {
			return fmt.Errorf("unknown standby MLD group %q", standbyGroup)
		}
	}
	return nil
}
