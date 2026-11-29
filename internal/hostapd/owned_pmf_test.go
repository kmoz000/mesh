package hostapd

import (
	"strings"
	"testing"
	"time"
)

func TestEnrichOwnedPMFRequiresExactLiveIdentity(t *testing.T) {
	status := "bssid[0]=02:01:02:03:04:05\nssid[0]=wmesh-bh\nfreq=6595\n"
	conf := "interface=wmbh0\nctrl_interface=/var/run/hostapd-wifi2\nssid=wmesh-bh\nop_class=137\nchannel=129\nwpa=2\nwpa_key_mgmt=SAE\nieee80211w=2\nsae_password=secret\n"
	a := APIdentity{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, SSID: "wmesh-bh", AKM: "SAE", FrequencyMHz: 6595, ObservedAt: time.Now()}
	got, err := EnrichOwnedPMF(a, status, conf, "wmbh0", "/var/run/hostapd-wifi2")
	if err != nil || !got.PMFKnown || got.PMF != 2 {
		t.Fatalf("valid owned PMF missing: %+v %v", got, err)
	}
	for _, tc := range []struct{ name, status, conf string }{
		{"BSSID mismatch", strings.Replace(status, "04:05", "04:06", 1), conf},
		{"SSID mismatch", strings.Replace(status, "wmesh-bh", "other", 1), conf},
		{"frequency mismatch", strings.Replace(status, "6595", "6535", 1), conf},
		{"channel mismatch", status, strings.Replace(conf, "channel=129", "channel=117", 1)},
		{"interface mismatch", status, strings.Replace(conf, "interface=wmbh0", "interface=wmbh1", 1)},
		{"PMF absent", status, strings.Replace(conf, "ieee80211w=2\n", "", 1)},
		{"duplicate PMF", status, conf + "ieee80211w=0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := EnrichOwnedPMF(a, tc.status, tc.conf, "wmbh0", "/var/run/hostapd-wifi2")
			if err != ErrOwnedPMF || result.PMFKnown || strings.Contains(err.Error(), "secret") {
				t.Fatalf("mismatch trusted: %+v %v", result, err)
			}
		})
	}
}
