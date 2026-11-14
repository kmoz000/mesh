// Package meshpoint forms and manages a secured IEEE 802.11s mesh point using
// the standard Linux nl80211 ABI and a running wpa_supplicant control socket.
package meshpoint

import (
	"errors"
	"strconv"
	"strings"
)

// Config describes one runtime 802.11s mesh-point interface.
type Config struct {
	Phy          int
	IfName       string
	MeshID       string
	SAEPassword  string
	FrequencyMHz int
	Forwarding   bool
	Bridge       string
	GlobalCtrl   string
	CtrlDir      string
}

const (
	defaultGlobalCtrl = "/var/run/wpa_supplicantglobal"
	defaultCtrlDir    = "/var/run/wpa_supplicant"
)

func (c Config) withDefaults() Config {
	if c.GlobalCtrl == "" {
		c.GlobalCtrl = defaultGlobalCtrl
	}
	if c.CtrlDir == "" {
		c.CtrlDir = defaultCtrlDir
	}
	return c
}

func validate(c Config) error {
	if c.Phy < 0 || !validControlName(c.IfName) {
		return errors.New("meshpoint: valid Phy and IfName are required")
	}
	if c.Bridge != "" && !validControlName(c.Bridge) {
		return errors.New("meshpoint: invalid bridge name")
	}
	if len(c.MeshID) == 0 || len(c.MeshID) > 32 {
		return errors.New("meshpoint: MeshID must be 1..32 bytes")
	}
	if c.SAEPassword == "" {
		return errors.New("meshpoint: SAEPassword is required")
	}
	if c.FrequencyMHz <= 0 {
		return errors.New("meshpoint: FrequencyMHz is required")
	}
	for _, s := range []string{c.IfName, c.MeshID, c.SAEPassword, c.Bridge, c.GlobalCtrl, c.CtrlDir} {
		if strings.IndexByte(s, 0) >= 0 || strings.ContainsAny(s, "\r\n") {
			return errors.New("meshpoint: control values cannot contain NUL or newlines")
		}
	}
	if strings.Contains(c.CtrlDir, "\t") {
		return errors.New("meshpoint: control directory cannot contain tabs")
	}
	return nil
}

func validControlName(s string) bool {
	return s != "" && len(s) <= 15 && !strings.ContainsAny(s, " \t\r\n\x00")
}

func quoteControl(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func interfaceAddCmd(ifname, ctrlDir string) string {
	return "INTERFACE_ADD " + strings.Join([]string{ifname, "", "nl80211", ctrlDir}, "\t")
}

// netCommands uses wpa_supplicant's mesh mode (5), SAE, mandatory protected
// management frames and in-kernel mesh forwarding. No vendor command is used.
func netCommands(c Config, id string) []string {
	fwd := "0"
	if c.Forwarding {
		fwd = "1"
	}
	return []string{
		"SET_NETWORK " + id + " ssid " + quoteControl(c.MeshID),
		"SET_NETWORK " + id + " mode 5",
		"SET_NETWORK " + id + " frequency " + strconv.Itoa(c.FrequencyMHz),
		"SET_NETWORK " + id + " key_mgmt SAE",
		"SET_NETWORK " + id + " sae_password " + quoteControl(c.SAEPassword),
		"SET_NETWORK " + id + " ieee80211w 2",
		"SET_NETWORK " + id + " pairwise CCMP",
		"SET_NETWORK " + id + " group CCMP",
		"SET_NETWORK " + id + " mesh_fwding " + fwd,
		"ENABLE_NETWORK " + id,
	}
}

func networkID(reply string) string {
	r := strings.TrimSpace(reply)
	if r == "" || strings.HasPrefix(r, "FAIL") {
		return ""
	}
	for _, c := range r {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return r
}

func statusField(status, key string) string {
	for _, line := range strings.Split(status, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, key+"=") {
			return line[len(key)+1:]
		}
	}
	return ""
}

func statusActive(status string) bool {
	return statusField(status, "wpa_state") == "COMPLETED"
}
