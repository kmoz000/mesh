package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestStandaloneBSSProfile(t *testing.T) {
	for _, tc := range []struct{ class, center int }{{134, 15}, {137, 31}} {
		conf := trialConfig(apRadio{Freq: 5955, Channel: 1, Center: tc.center, Beacon: 100, Class: tc.class}, "cap012345671", "trial", "/tmp/private/ctrl", strings.Repeat("a", 48))
		p := apFields(conf)
		if p["op_class"] != fmt.Sprint(tc.class) || p["eht_oper_centr_freq_seg0_idx"] != fmt.Sprint(tc.center) || p["beacon_int"] != "100" || p["interface"] != "cap012345671" || p["ieee80211w"] != "2" || p["wpa_key_mgmt"] != "SAE" || p["sae_pwe"] != "1" || p["rsn_pairwise"] != "CCMP" {
			t.Fatal("isolated BSS radio/security profile mismatch")
		}
		if _, ok := p["bridge"]; ok {
			t.Fatal("isolated BSS joined bridge")
		}
	}
}

func TestStandalone2GProfile(t *testing.T) {
	p := apFields(trialConfig(apRadio{Freq: 2417, Channel: 2, Center: 2, Beacon: 100, Class: 81}, "capabcdefgh1", "trial", "/tmp/private/ctrl", strings.Repeat("a", 48)))
	if p["hw_mode"] != "g" || p["channel"] != "2" || p["op_class"] != "81" || p["ieee80211ac"] != "" || p["ieee80211w"] != "2" || p["wpa_key_mgmt"] != "SAE" || p["bridge"] != "" {
		t.Fatal("2.4 GHz profile mismatch")
	}
}

func TestAPReceiptOmitsRawDriverText(t *testing.T) {
	const log = "sae_password=hidden\nWPA: pairwise key handshake completed secret=hidden\nNL80211_CMD_DEL_STATION reason_code=8 extra=hidden\n"
	var out strings.Builder
	writeAPEvents(&out, strings.NewReader(log))
	if got, want := out.String(), "AP_EVENT WPA: pairwise key handshake completed\nAP_EVENT NL80211_CMD_DEL_STATION reason_code=8\n"; got != want {
		t.Fatalf("receipt %q, want %q", got, want)
	}
}

func TestFTProfileRequiresExpectedPeersAndSuite(t *testing.T) {
	base := trialConfig(apRadio{Freq: 2417, Channel: 2, Class: 81}, "capa", "trial", "/tmp/ctrl", strings.Repeat("a", 48))
	my := ftBSS{BSSID: "06:03:7f:12:15:15"}
	peer := ftBSS{BSSID: "0a:03:7f:12:15:15"}
	key := []byte(strings.Repeat("k", 32))
	profile, err := ftConfig(base, my, peer, key, "deaf", false)
	if err != nil {
		t.Fatal(err)
	}
	f := apFields(profile)
	if f["wpa_key_mgmt"] != "FT-SAE" || f["ieee80211w"] != "2" || f["ft_over_ds"] != "0" || f["mobility_domain"] != "deaf" || f["pmk_r1_push"] != "1" || !strings.HasPrefix(f["r0kh"], peer.BSSID+" t2-0a037f121515 ") || !strings.HasPrefix(f["r1kh"], peer.BSSID+" "+peer.BSSID+" ") {
		t.Fatal("unexpected FT profile")
	}
	overDS, err := ftConfig(base, my, peer, key, "deaf", true)
	if err != nil || apFields(overDS)["ft_over_ds"] != "1" {
		t.Fatal("FT-over-DS activation mismatch")
	}
	for _, p := range []ftBSS{my, {BSSID: "ff:03:7f:12:15:15"}, {BSSID: "bogus"}} {
		if _, err := ftConfig(base, my, p, key, "deaf", false); err == nil {
			t.Fatal("accepted invalid FT identity")
		}
	}
	if _, err := ftConfig(base, my, peer, nil, "deaf", false); err == nil {
		t.Fatal("accepted missing RRB key")
	}
}

func TestTrial5GHz80MHz(t *testing.T) {
	for _, tc := range []struct {
		channel int
		side    string
	}{{149, "+"}, {153, "-"}, {157, "+"}, {161, "-"}} {
		p := apFields(trialConfig(apRadio{Channel: tc.channel, Center: 155, Class: 128, Beacon: 100}, "test", "ssid", "/tmp/run", strings.Repeat("a", 48)))
		if p["op_class"] != "128" || p["ht_capab"] != "[HT40"+tc.side+"]" || p["vht_oper_chwidth"] != "1" || p["he_oper_chwidth"] != "1" || p["eht_oper_chwidth"] != "1" || p["eht_oper_centr_freq_seg0_idx"] != "155" || p["ieee80211w"] != "2" || p["wpa_key_mgmt"] != "SAE" {
			t.Fatal("5 GHz profile mismatch")
		}
	}
}
