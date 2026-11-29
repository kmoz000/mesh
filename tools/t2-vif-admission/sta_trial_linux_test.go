package main

import "testing"

func TestRejectMisdirectedAssociation(t *testing.T) {
	const ap = "02:03:7f:12:43:45"
	const station = "02:ca:11:00:00:05"
	success := func() map[string]string {
		return map[string]string{"id": "0", "ssid": testSSID, "bssid": ap, "address": station, "wpa_state": "COMPLETED", "freq": "5955", "key_mgmt": "SAE"}
	}
	if err := verifyCompletedStation(success(), ap, station); err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{"id": "-1", "wpa_state": "SCANNING", "ssid": "wmesh-bh", "bssid": "02:03:7f:12:43:43", "address": "00:03:7f:12:0a:0a", "freq": "6595", "key_mgmt": "NONE"} {
		m := success()
		m[field] = value
		if err := verifyCompletedStation(m, ap, station); err == nil {
			t.Fatal("accepted mismatched", field)
		}
	}
}
