package hostapd

import (
	"strings"
	"testing"
	"time"
)

func TestParseAPIdentityLiveShapeAndUnknownPMF(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	status := "bss[0]=wmbh0\nbssid[0]=02:03:7f:12:dd:df\nssid[0]=wmesh-bh\nfreq=6595\nnum_sta[0]=1\n"
	config := "bssid=02:03:7f:12:dd:df\nssid=wmesh-bh\nwpa=2\nkey_mgmt=SAE\nrsn_pairwise_cipher=CCMP\n"
	a, err := ParseAPIdentity(status, config, now)
	if err != nil {
		t.Fatal(err)
	}
	if a.SSID != "wmesh-bh" || a.AKM != "SAE" || a.FrequencyMHz != 6595 ||
		a.PMFKnown || a.Complete() || a.ObservedAt != now {
		t.Fatalf("incomplete live AP identity must expose unknown PMF: %+v", a)
	}
	a, err = ParseAPIdentity(status, config+"ieee80211w=2\n", now)
	if err != nil || !a.Complete() || !a.PMFKnown || a.PMF != 2 {
		t.Fatalf("explicit PMF readback not accepted: %+v err=%v", a, err)
	}
}

func TestParseAPIdentityRejectsConflictsAndInvalidIdentity(t *testing.T) {
	now := time.Now()
	baseStatus := "bssid[0]=02:03:7f:12:dd:df\nssid[0]=wmesh-bh\nfreq=6595\n"
	baseConfig := "bssid=02:03:7f:12:dd:df\nssid=wmesh-bh\nkey_mgmt=SAE\n"
	for _, tc := range []struct{ name, status, config string }{
		{"BSSID mismatch", baseStatus, strings.Replace(baseConfig, "dd:df", "dd:de", 1)},
		{"SSID mismatch", baseStatus, strings.Replace(baseConfig, "wmesh-bh", "guest", 1)},
		{"multicast BSSID", strings.Replace(baseStatus, "02:03", "03:03", 1), strings.Replace(baseConfig, "02:03", "03:03", 1)},
		{"failed reply", "FAIL\n", baseConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if a, err := ParseAPIdentity(tc.status, tc.config, now); err == nil {
				t.Fatalf("accepted conflicting or invalid AP: %+v", a)
			}
		})
	}
}
