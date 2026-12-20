package backhaul

import (
	"strings"
	"testing"
)

func mloTestConfig() MLOConfig {
	return MLOConfig{
		MLDPhyName: "mld-phy0", MLDIfName: "wmbhmld0", SSID: "wmesh-mlo", SAEPassword: "aabb",
		Links: []MLOLinkConfig{{PhyName: "phy3", Phy: 3, IfName: "wmbhml0", FreqMHz: 6595}, {PhyName: "phy4", Phy: 4, IfName: "wmbhml1", FreqMHz: 5955}},
	}.withDefaults()
}

func TestMLOLinkConfScansOnlyItsOwnChannel(t *testing.T) {
	cfg := mloTestConfig()
	c := mloLinkConf(cfg, cfg.Links[1], "00:03:7f:12:79:79")
	for _, want := range []string{
		"ctrl_interface=/var/run/wpa_supplicant-wmbhml1\n", "sta_mld_addr=00:03:7f:12:79:79\n", "num_mlo_links=2\n",
		"allow_non_ml_assoc=0\n", "\tscan_freq=5955\n", "\tssid=\"wmesh-mlo\"\n", "\tkey_mgmt=SAE\n", "\tieee80211w=2\n", "\tsae_password=\"aabb\"\n",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("link config lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "6595") {
		t.Errorf("link config names its partner's channel:\n%s", c)
	}
	cfg.Links[1].FreqMHz = 0
	if strings.Contains(mloLinkConf(cfg, cfg.Links[1], "00:03:7f:12:79:79"), "scan_freq") {
		t.Error("a link without a known channel must scan the whole band")
	}
}

func TestInterfaceAddFileCmd(t *testing.T) {
	got := interfaceAddFileCmd("wmbhml0", "/var/run/wmeshd-wmbhml0.conf", "/var/run/wpa_supplicant")
	want := "INTERFACE_ADD wmbhml0\t/var/run/wmeshd-wmbhml0.conf\tnl80211\t/var/run/wpa_supplicant-wmbhml0"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestMLOState(t *testing.T) {
	cfg := mloTestConfig()
	done := "bssid=02:03:7f:12:56:57\nfreq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
	partner := "bssid=02:03:7f:12:cd:cf\nfreq=6595\nwpa_state=ASSOCIATED\n"
	stalePartner := "bssid=02:03:7f:12:cd:cf\nfreq=0\nwpa_state=ASSOCIATED\n"
	cases := []struct {
		name             string
		status           map[string]string
		primary          string
		active           int
		complete, rejoin bool
	}{
		{"both links", map[string]string{"wmbhml0": partner, "wmbhml1": done}, "wmbhml1", 2, true, false},
		{"stale associated partner from T2", map[string]string{"wmbhml0": stalePartner, "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"missing partner frequency", map[string]string{"wmbhml0": "bssid=02:03:7f:12:cd:cf\nwpa_state=ASSOCIATED\n", "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"partner on wrong channel", map[string]string{"wmbhml0": "bssid=02:03:7f:12:cd:cf\nfreq=5955\nwpa_state=ASSOCIATED\n", "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"partner on other network", map[string]string{"wmbhml0": "bssid=02:03:7f:12:cd:cf\nfreq=6595\nssid=guest\nwpa_state=ASSOCIATED\n", "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"partner missing BSSID", map[string]string{"wmbhml0": "freq=6595\nwpa_state=ASSOCIATED\n", "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"partner invalid BSSID", map[string]string{"wmbhml0": "bssid=ff:ff:ff:ff:ff:ff\nfreq=6595\nwpa_state=ASSOCIATED\n", "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"primary on wrong channel", map[string]string{"wmbhml0": partner, "wmbhml1": "bssid=02:03:7f:12:56:57\nfreq=6595\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"}, "", 0, false, true},
		{"primary missing BSSID", map[string]string{"wmbhml0": partner, "wmbhml1": "freq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"}, "", 0, false, true},
		{"stale completed primary", map[string]string{"wmbhml0": stalePartner, "wmbhml1": "bssid=02:03:7f:12:56:57\nfreq=0\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"}, "", 0, false, true},
		{"one link", map[string]string{"wmbhml0": "wpa_state=DISCONNECTED\n", "wmbhml1": done}, "wmbhml1", 1, false, false},
		{"handshake", map[string]string{"wmbhml0": partner, "wmbhml1": "wpa_state=4WAY_HANDSHAKE\n"}, "", 0, false, true},
		{"scanning", map[string]string{"wmbhml0": "wpa_state=DISCONNECTED\n", "wmbhml1": "wpa_state=SCANNING\n"}, "", 0, false, true},
		{"gave up", map[string]string{"wmbhml0": "wpa_state=DISCONNECTED\n", "wmbhml1": "wpa_state=DISCONNECTED\n"}, "", 0, false, false},
		{"other network", map[string]string{"wmbhml0": partner, "wmbhml1": "ssid=guest\nwpa_state=COMPLETED\n"}, "", 0, false, true},
	}
	for _, c := range cases {
		st := mloState(cfg, c.status)
		if st.Primary != c.primary || len(st.Active) != c.active || st.Complete(2) != c.complete || st.Rejoining != c.rejoin {
			t.Errorf("%s: got primary=%q active=%v complete=%t rejoining=%t", c.name, st.Primary, st.Active, st.Complete(2), st.Rejoining)
		}
	}
	if st := mloState(cfg, cases[0].status); st.Active[0] != "wmbhml1" || st.PeerBSSIDs["wmbhml0"] != "02:03:7f:12:cd:cf" {
		t.Errorf("primary must lead the active list and partner BSSIDs be kept: %+v", st)
	}
	cfg.Links[0].FreqMHz = 0
	if st := mloState(cfg, map[string]string{"wmbhml0": "bssid=02:03:7f:12:cd:cf\nfreq=5745\nwpa_state=ASSOCIATED\n", "wmbhml1": done}); !st.Complete(2) {
		t.Errorf("scan-based link rejected an observed channel: %+v", st)
	}
}
