//go:build linux

package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

var rootAPToken = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)

type rootAPConfig struct {
	Interface, Bridge, SSID, Radio, Band string
	Channel, Center, WidthMHz            int
	WDS, MultiAPBackhaul                 bool
}

func validRootAPChannel(control, center int) bool {
	if control < 1 || control > 233 || control%4 != 1 || center < 15 || center > 207 || (center-15)%32 != 0 {
		return false
	}
	d := control - center
	return d == -14 || d == -10 || d == -6 || d == -2 || d == 2 || d == 6 || d == 10 || d == 14
}

func validRootAP5GHzChannel(control, center int) bool {
	return center == 155 && (control == 149 || control == 153 || control == 157 || control == 161)
}

func validRootAP320Channel(control, center int) bool {
	if control < 1 || control > 233 || control%4 != 1 || center < 31 || center > 191 || (center-31)%32 != 0 {
		return false
	}
	d := control - center
	if d < 0 {
		d = -d
	}
	return d >= 2 && d <= 30 && d%4 == 2
}

// renderRootAPConfig keeps the derived SAE password out of process arguments
// and logs. The caller writes this to a root-only file in volatile storage.
func renderRootAPConfig(c rootAPConfig, password string) (string, error) {
	if !rootAPToken.MatchString(c.Interface) || !strings.HasPrefix(c.Interface, "wmbh") || len(c.Interface) >= 16 ||
		!rootAPToken.MatchString(c.Bridge) || len(c.Bridge) >= 16 ||
		!rootAPToken.MatchString(c.SSID) || !rootAPToken.MatchString(c.Radio) || len(c.Radio) >= 16 ||
		len(password) != 64 {
		return "", errors.New("invalid root AP interface, bridge, SSID, radio, channel, center or key")
	}
	var radioProfile string
	switch c.Band {
	case "6g":
		width := c.WidthMHz
		if width == 0 {
			width = 160 // Preserve the measured T2 default.
		}
		switch width {
		case 160:
			if !validRootAPChannel(c.Channel, c.Center) {
				return "", errors.New("invalid 160 MHz 6 GHz root AP channel or center")
			}
			radioProfile = fmt.Sprintf("op_class=134\nieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\neht_oper_chwidth=2\neht_oper_centr_freq_seg0_idx=%d\n", c.Center)
		case 320:
			if !validRootAP320Channel(c.Channel, c.Center) {
				return "", errors.New("invalid 320 MHz 6 GHz root AP channel or center")
			}
			// In 6 GHz hostapd derives width from op_class, not
			// eht_oper_chwidth. A fixed primary 129 uses center 159.
			radioProfile = fmt.Sprintf("op_class=137\nieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\neht_oper_centr_freq_seg0_idx=%d\n", c.Center)
		default:
			return "", errors.New("6 GHz root AP width must be 160 or 320 MHz")
		}
	case "5g":
		if c.WidthMHz != 0 && c.WidthMHz != 80 {
			return "", errors.New("5 GHz root AP width must be 80 MHz")
		}
		if !validRootAP5GHzChannel(c.Channel, c.Center) {
			return "", errors.New("invalid 5 GHz root AP channel or center")
		}
		// QSDK's wifi1 EHT80 profile requires a secondary 20 MHz channel
		// offset. Pair 149/153 and 157/161, as in its hostapd config.
		secondaryOffset := "[HT40+]"
		if c.Channel == 153 || c.Channel == 161 {
			secondaryOffset = "[HT40-]"
		}
		radioProfile = fmt.Sprintf("ieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\nht_capab=%s\neht_oper_chwidth=1\neht_oper_centr_freq_seg0_idx=%d\n", secondaryOffset, c.Center)
	default:
		return "", errors.New("root AP band must be 5g or 6g")
	}
	wds := ""
	if c.WDS {
		wds = "wds_sta=1\nwds_bridge=" + c.Bridge + "\n"
	}
	multiAP := ""
	if c.MultiAPBackhaul {
		if !c.WDS {
			return "", errors.New("Multi-AP backhaul requires WDS")
		}
		multiAP = "multi_ap=1\n"
	}
	return fmt.Sprintf("interface=%s\ndriver=nl80211\nctrl_interface=/var/run/hostapd-%s\nbridge=%s\n%s%sssid=%s\nhw_mode=a\nchannel=%d\n%swmm_enabled=1\nwpa=2\nwpa_key_mgmt=SAE\nsae_password=%s\nsae_pwe=2\nieee80211w=2\nwpa_pairwise=CCMP\n",
		c.Interface, c.Radio, c.Bridge, wds, multiAP, c.SSID, c.Channel, radioProfile, password), nil
}

func writePrivateAtomic(path string, data []byte) error {
	if !filepath.IsAbs(path) {
		return errors.New("output path must be absolute")
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".wmeshd-root-ap-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func runRootAP(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: root-ap <render|mlo-preflight|mlo-lease|mlo-trial> ...")
	}
	switch args[0] {
	case "render":
		return rootAPRender(args[1:])
	case "mlo-trial", "mlo-lease":
		return rootAPMLO(args[1:], args[0])
	case "mlo-preflight":
		return rootAPMLOPreflight(args[1:])
	default:
		return errors.New("usage: root-ap <render|mlo-preflight|mlo-lease|mlo-trial> ...")
	}
}

func readRootAPSAEFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || !ok || owner.Uid != 0 {
		return nil, errors.New("SAE file must be root-owned, regular, and mode 0600")
	}
	return readPrivateFile(path, 128)
}

func rootAPRender(args []string) error {
	fs := flag.NewFlagSet("root-ap render", flag.ContinueOnError)
	saeFile := fs.String("sae-file", "", "owner-only file with the derived 64-hex SAE password")
	output := fs.String("output", "", "private hostapd config output path")
	iface := fs.String("if", "wmbh0", "dedicated AP interface")
	radio := fs.String("radio", "wifi2", "QSDK radio interface")
	band := fs.String("band", "6g", "5g or 6g radio profile")
	bridge := fs.String("bridge", "br-lan", "root bridge")
	ssid := fs.String("ssid", "wmesh-bh", "backhaul SSID")
	channel := fs.Int("channel", 129, "6 GHz control channel")
	center := fs.Int("center", 143, "operating center channel (143 for 160 MHz; 159 for 320 MHz on channel 129)")
	width := fs.Int("width", 0, "6 GHz width: 160 (default) or 320 MHz; 5 GHz width: 80 MHz")
	wds := fs.Bool("wds", false, "allow four-address station forwarding into the configured bridge")
	multiAP := fs.Bool("multi-ap-backhaul", false, "advertise a Multi-AP backhaul BSS; requires -wds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cleanOutput := filepath.Clean(*output)
	if fs.NArg() != 0 || *saeFile == "" || *output == "" || !strings.HasPrefix(cleanOutput, "/tmp/") {
		return errors.New("root-ap render needs -sae-file and a /tmp output path")
	}
	secret, err := readRootAPSAEFile(*saeFile)
	if err != nil {
		return err
	}
	defer clear(secret)
	password := strings.TrimSpace(string(secret))
	if len(password) != 64 {
		return errors.New("SAE file must contain exactly 64 hex characters")
	}
	if _, err := hex.DecodeString(password); err != nil {
		return errors.New("SAE file must contain exactly 64 hex characters")
	}
	config, err := renderRootAPConfig(rootAPConfig{*iface, *bridge, *ssid, *radio, *band, *channel, *center, *width, *wds, *multiAP}, password)
	if err != nil {
		return err
	}
	return writePrivateAtomic(*output, []byte(config))
}
