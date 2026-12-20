package backhaul

import (
	"strconv"
	"strings"
)

// MLOLinkConfig is one link of a multi-link backhaul station: a station vdev
// on one radio, affiliated with the shared multi-link device.
type MLOLinkConfig struct {
	PhyName string // wiphy name of the radio, e.g. "phy3"
	Phy     int    // wiphy index of the radio (Radio.Index)
	IfName  string // link vdev name to create, e.g. "wmbhml0"
	FreqMHz int    // the access point link's frequency on this radio; 0 scans the whole band
}

// MLOConfig describes a multi-link (802.11be MLO) backhaul station: one
// multi-link device carrying the traffic and one link vdev per radio.
type MLOConfig struct {
	MLDPhyName  string // wiphy that hosts multi-link devices, e.g. "mld-phy0"
	MLDIfName   string // multi-link device name, e.g. "wmbhmld0"
	Links       []MLOLinkConfig
	SSID        string
	SAEPassword string
	GlobalCtrl  string
	CtrlDir     string // per-link control sockets live in CtrlDir-<ifname>
}

func (c MLOConfig) withDefaults() MLOConfig {
	if c.GlobalCtrl == "" {
		c.GlobalCtrl = defaultGlobalCtrl
	}
	if c.CtrlDir == "" {
		c.CtrlDir = defaultCtrlDir
	}
	return c
}

// mloLinkConf renders the supplicant configuration of one link. The multi-link
// options are global configuration lines on this platform's supplicant and
// cannot be set over the control socket, so each link is added from a file.
//
// The scan is pinned to the link's own channel. Measured on the reference
// device: a link vdev that is told to scan its partner's channel as well never
// joins, a full-band scan rejoins in 1.75 s, and its own channel in 0.53 s.
func mloLinkConf(cfg MLOConfig, link MLOLinkConfig, mldAddr string) string {
	var b strings.Builder
	b.WriteString("ctrl_interface=" + cfg.CtrlDir + "-" + link.IfName + "\n")
	b.WriteString("pmf=2\nsae_pwe=2\n")
	b.WriteString("sta_mld_addr=" + mldAddr + "\n")
	b.WriteString("num_mlo_links=" + strconv.Itoa(len(cfg.Links)) + "\n")
	b.WriteString("preferred_assoc_link=0\nallow_non_ml_assoc=0\nmlo_skip_link_time=0\n")
	b.WriteString("network={\n\tscan_ssid=1\n")
	if link.FreqMHz > 0 {
		b.WriteString("\tscan_freq=" + strconv.Itoa(link.FreqMHz) + "\n")
	}
	b.WriteString("\tssid=" + qc(cfg.SSID) + "\n")
	b.WriteString("\tkey_mgmt=SAE\n\tieee80211w=2\n")
	b.WriteString("\tsae_password=" + qc(cfg.SAEPassword) + "\n")
	b.WriteString("\tpairwise=CCMP\n\tgroup=CCMP\n}\n")
	return b.String()
}

// interfaceAddFileCmd is INTERFACE_ADD for a vdev configured from a file.
func interfaceAddFileCmd(ifname, confPath, ctrlDir string) string {
	return "INTERFACE_ADD " + strings.Join([]string{ifname, confPath, "nl80211", ctrlDir + "-" + ifname}, "\t")
}

// MLOState is what the supplicant reports for a multi-link station. One link
// carries the association and the keys and reads COMPLETED; its partners read
// ASSOCIATED. A partner can retain ASSOCIATED and a BSSID with freq=0 after
// losing its radio path, so that state alone does not make it active.
type MLOState struct {
	Primary    string   // link that holds the association; "" when not joined
	Active     []string // links that are part of the association, primary first
	Rejoining  bool     // some link is scanning, authenticating or in the handshake
	PeerBSSIDs map[string]string
}

// Complete reports whether the station is joined with every configured link.
func (s MLOState) Complete(links int) bool { return s.Primary != "" && len(s.Active) == links }

// mloStatusMatchesLink rejects stale or unrelated STATUS replies before a
// link can count toward MLO capacity or survival. A zero configured frequency
// permits scan-based discovery; a pinned link must report its own channel.
func mloStatusMatchesLink(link MLOLinkConfig, status string) bool {
	freq, err := strconv.Atoi(statusField(status, "freq"))
	if err != nil || freq <= 0 || (link.FreqMHz > 0 && freq != link.FreqMHz) {
		return false
	}
	mac, ok := parseMAC(statusField(status, "bssid"))
	if !ok || mac == [6]byte{} || mac[0]&1 != 0 {
		return false
	}
	return true
}

// mloState folds the per-link STATUS replies (keyed by link name, in the
// configured order) into one state.
func mloState(cfg MLOConfig, status map[string]string) MLOState {
	st := MLOState{PeerBSSIDs: map[string]string{}}
	for _, l := range cfg.Links {
		s := status[l.IfName]
		if statusComplete(s) && statusField(s, "ssid") == cfg.SSID && mloStatusMatchesLink(l, s) {
			st.Primary = l.IfName
			break
		}
	}
	for _, l := range cfg.Links {
		s := status[l.IfName]
		state := statusField(s, "wpa_state")
		if b := statusField(s, "bssid"); b != "" {
			st.PeerBSSIDs[l.IfName] = b
		}
		switch {
		case l.IfName == st.Primary:
			st.Active = append([]string{l.IfName}, st.Active...)
		case st.Primary != "" && state == "ASSOCIATED" && mloStatusMatchesLink(l, s) &&
			(statusField(s, "ssid") == "" || statusField(s, "ssid") == cfg.SSID):
			st.Active = append(st.Active, l.IfName)
		case st.Primary == "" && statusReconnecting(s):
			st.Rejoining = true
		}
	}
	return st
}
