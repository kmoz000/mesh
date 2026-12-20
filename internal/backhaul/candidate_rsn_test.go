package backhaul

import (
	"strings"
	"testing"
	"time"
)

func TestCandidateSecurityFromT2Scan(t *testing.T) {
	// Relay BSS readback, 29 Nov 2026. The driver omitted ieee80211w.
	const ie = "30140100000fac040100000fac040100000fac08cc00"
	const flags = "[WPA2-SAE-CCMP][SAE-H2E][ESS]"
	base := "bssid=02:03:7f:12:dd:df\nfreq=6595\nssid=wmesh-bh\nage=1\nflags=" + flags + "\n"
	row := candidateRow{bssid: [6]byte{2, 3, 0x7f, 0x12, 0xdd, 0xdf}, ssid: "wmesh-bh", freq: 6595, signal: -42, flags: flags}
	for _, tc := range []struct {
		name, detail string
		pmf          uint8
		known        bool
	}{
		{"same RSN in probe and beacon", "ie=" + ie + "\nbeacon_ie=" + ie, 2, true},
		{"optional PMF", "ie=" + strings.Replace(ie, "cc00", "8000", 1), 1, true},
		{"required without capable", "ie=" + strings.Replace(ie, "cc00", "4000", 1), 0, false},
		{"AKM contradicts SAE flag", "ie=" + strings.Replace(ie, "ac08", "ac02", 1), 0, false},
		{"PMF contradicts explicit mode", "ieee80211w=1\nie=" + ie, 0, false},
		{"conflicting beacon", "ie=" + ie + "\nbeacon_ie=" + strings.Replace(ie, "cc00", "8000", 1), 0, false},
		{"duplicate RSN", "ie=" + ie + ie, 0, false},
		{"partial IE", "ie=" + ie + "ff", 0, false},
		{"short suite list", "ie=" + strings.Replace(ie, "04010000", "04020000", 1), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, ok := candidateFromDetail(row, base+tc.detail, time.Now(), 3*time.Second)
			if !ok || c.PMF != tc.pmf || c.PMFKnown != tc.known {
				t.Fatalf("got %+v, ok=%t", c, ok)
			}
		})
	}
	if _, ok := candidateFromDetail(row, strings.Replace(base, "age=1", "age=92", 1)+"ie="+ie, time.Now(), 3*time.Second); ok {
		t.Fatal("old live record became eligible as a fresh candidate")
	}
}
