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
