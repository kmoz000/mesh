// Package mloap builds and guards an opt-in root MLO AP BSS trial. It does not
// create, delete, or retune radio interfaces.
package mloap

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
)

var ErrProfile = errors.New("mloap: invalid or unsupported AP profile")

// Link describes an already owned MLD link VIF and its observed operating
// channel. The caller must independently confirm the VIF, phy and regulatory
// state immediately before starting a trial.
type Link struct {
	Interface, Radio string
	BSSID            [6]byte
	ID               uint8
	Band             string // 5g or 6g
	Channel, Center  int
	WidthMHz         int
}

type Profile struct {
	MLDAddress [6]byte
	Bridge     string
	SSID       string
	Links      []Link
}

func validToken(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, c := range s {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
			c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validMAC(m [6]byte) bool { return m != ([6]byte{}) && m[0]&1 == 0 }

func validChannel(l Link) bool {
	d := l.Channel - l.Center
	if d < 0 {
		d = -d
	}
	switch l.Band {
	case "5g":
		return l.WidthMHz == 80 && l.Channel >= 36 && l.Channel <= 177 &&
			l.Center >= 42 && l.Center <= 171 && (d == 2 || d == 6)
	case "6g":
		if l.Channel < 1 || l.Channel > 233 || l.Channel%4 != 1 {
			return false
		}
		switch l.WidthMHz {
		case 160:
			return l.Center >= 15 && l.Center <= 207 && (l.Center-15)%32 == 0 &&
				(d == 2 || d == 6 || d == 10 || d == 14)
		case 320:
			return l.Center >= 31 && l.Center <= 191 && (l.Center-31)%32 == 0 &&
				d >= 2 && d <= 30 && d%4 == 2
		}
	}
	return false
}

// Validate accepts two or more distinct link radios and checks the exact
// channel/width combination. A radio capability and regulatory check is still
// required from the runtime caller; this package cannot infer either.
func (p Profile) Validate() error {
	if !validMAC(p.MLDAddress) || !validToken(p.Bridge, 15) ||
		!validToken(p.SSID, 32) || len(p.Links) < 2 || len(p.Links) > 4 {
		return ErrProfile
	}
	ids := map[uint8]bool{}
	ifaces, radios, bssids := map[string]bool{}, map[string]bool{}, map[[6]byte]bool{}
	for _, l := range p.Links {
		if !validToken(l.Interface, 15) || !validToken(l.Radio, 15) ||
			!validMAC(l.BSSID) || !validChannel(l) || l.ID > 15 ||
			ids[l.ID] || ifaces[l.Interface] || radios[l.Radio] || bssids[l.BSSID] {
			return ErrProfile
		}
		ids[l.ID], ifaces[l.Interface], radios[l.Radio], bssids[l.BSSID] = true, true, true, true
	}
	return nil
}

func macString(m [6]byte) string { return net.HardwareAddr(m[:]).String() }

// Render emits one private hostapd BSS config per observed link. Link IDs and
// MACs are sorted together so a different input order cannot change the MLD
// identity. The SAE value must be a derived 64-character hexadecimal password;
// callers must write each config to a root-owned 0600 volatile file.
func (p Profile) Render(sae string) (map[string]string, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if len(sae) != 64 {
		return nil, ErrProfile
	}
	for _, c := range sae {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
			continue
		}
		return nil, ErrProfile
	}
	links := append([]Link(nil), p.Links...)
	sort.Slice(links, func(i, j int) bool { return links[i].ID < links[j].ID })
	macs, ids := make([]string, len(links)), make([]string, len(links))
	for i, l := range links {
		macs[i], ids[i] = macString(l.BSSID), fmt.Sprint(l.ID)
	}
	out := make(map[string]string, len(links))
	for _, l := range links {
		var opClass, ehtWidth int
		var ht string
		if l.Band == "5g" {
			opClass, ehtWidth = 128, 1
			if l.Channel < l.Center {
				ht = "ht_capab=[HT40+]\n"
			} else {
				ht = "ht_capab=[HT40-]\n"
			}
		} else if l.WidthMHz == 160 {
			opClass, ehtWidth = 134, 2
		} else {
			opClass = 137 // 6 GHz EHT320 width comes from op_class
		}
		var b strings.Builder
		fmt.Fprintf(&b, "driver=nl80211\ninterface=%s\nctrl_interface=/var/run/hostapd-%s\nwds_bridge=%s\nssid=%s\nhw_mode=a\nchannel=%d\nop_class=%d\nieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\n%s",
			l.Interface, l.Radio, p.Bridge, p.SSID, l.Channel, opClass, ht)
		if ehtWidth != 0 {
			fmt.Fprintf(&b, "eht_oper_chwidth=%d\n", ehtWidth)
		}
		fmt.Fprintf(&b, "eht_oper_centr_freq_seg0_idx=%d\nwmm_enabled=1\nignore_broadcast_ssid=0\nwpa=2\nwpa_key_mgmt=SAE\nsae_password=%s\nsae_pwe=2\nieee80211w=2\nwpa_pairwise=CCMP\nmld_link_macs=%s\nmld_link_ids=%s\nmld_mac_addr=%s\n",
			l.Center, sae, strings.Join(macs, " "), strings.Join(ids, " "), macString(p.MLDAddress))
		out[l.Interface] = b.String()
	}
	return out, nil
}
