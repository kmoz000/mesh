package main

import (
	"strings"
	"testing"
)

func TestRejectMisdirectedAssociation(t *testing.T) {
	const ap = "02:03:7f:12:43:45"
	const station = "02:ca:11:00:00:05"
	success := func() map[string]string {
		return map[string]string{"id": "0", "ssid": testSSID, "bssid": ap, "address": station, "wpa_state": "COMPLETED", "freq": "5955", "key_mgmt": "SAE"}
	}
	if err := verifyCompletedStation(success(), ap, station, "5955", "SAE"); err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{"id": "-1", "wpa_state": "SCANNING", "ssid": "wmesh-bh", "bssid": "02:03:7f:12:43:43", "address": "00:03:7f:12:0a:0a", "freq": "6595", "key_mgmt": "NONE"} {
		m := success()
		m[field] = value
		if err := verifyCompletedStation(m, ap, station, "5955", "SAE"); err == nil {
			t.Fatal("accepted mismatched", field)
		}
	}
}

func TestStationChannelConstraints(t *testing.T) {
	for _, frequency := range []string{"2417", "5955"} {
		cfg := staConfig("/tmp/ctrl", "02:03:7f:12:43:45", "example", frequency, "SAE")
		for _, exact := range []string{"ctrl_interface=/tmp/ctrl", "freq_list=" + frequency, "scan_freq=" + frequency, "bssid=02:03:7f:12:43:45", "ssid=\"camesh-trial-local\"", "sae_password=\"example\"", "ieee80211w=2"} {
			if !strings.Contains(cfg, exact+"\n") {
				t.Fatalf("missing %q", exact)
			}
		}
		if strings.Contains(cfg, "%!") {
			t.Fatal("bad format arguments")
		}
	}
}

func TestFTOnlyStation(t *testing.T) {
	cfg := staConfig("/tmp/ctrl", "06:03:7f:12:15:15", "local-test", "2417", "FT-SAE")
	if !strings.Contains(cfg, " key_mgmt=FT-SAE\n") {
		t.Fatal("FT-only suite missing")
	}
	status := map[string]string{"id": "0", "wpa_state": "COMPLETED", "ssid": testSSID, "bssid": "06:03:7f:12:15:15", "address": "06:03:7f:12:83:83", "freq": "2417", "key_mgmt": "SAE"}
	if verifyCompletedStation(status, status["bssid"], status["address"], "2417", "FT-SAE") == nil {
		t.Fatal("accepted ordinary SAE for FT trial")
	}
	status["key_mgmt"] = "FT-SAE"
	if e := verifyCompletedStation(status, status["bssid"], status["address"], "2417", "FT-SAE"); e != nil {
		t.Fatal(e)
	}
}

func TestDSMobilityElement(t *testing.T) {
	for encoded, want := range map[string]bool{"0001003603ac4301": true, "3603ac4300": false, "3603aa4301": false, "3603ac43": false, "zz": false} {
		if dsMobilityDomain(encoded, "ac43") != want {
			t.Fatal(encoded)
		}
	}
}
