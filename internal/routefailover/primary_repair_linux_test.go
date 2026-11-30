//go:build linux

package routefailover

import (
	"net"
	"path/filepath"
	"strings"
	"testing"

	"wantasticmesh/internal/hostapd"
)

func repairControlFixture(t *testing.T, replies map[string]string) *hostapd.Conn {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mld0")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var buf [512]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			reply, ok := replies[string(buf[:n])]
			if !ok {
				reply = "FAIL\n"
			}
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	ctrl, err := hostapd.Open(path)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { ctrl.Close(); server.Close(); <-done })
	return ctrl
}

func TestPrimaryRepairUniqueWildcardProfileAndExactCachedTarget(t *testing.T) {
	const bssid = "02:00:00:31:81:61"
	const alternate = "02:00:00:d8:ca:52"
	replies := map[string]string{
		"LIST_NETWORKS":            "network id / ssid / bssid / flags\n0\tsim-mlo\tany\t[CURRENT]\n",
		"GET_NETWORK 0 ssid":       "\"sim-mlo\"\n",
		"GET_NETWORK 0 ieee80211w": "2\n",
		"GET_NETWORK 0 bssid":      "FAIL\n",
		"BSS " + bssid:             "bssid=" + bssid + "\nfreq=2412\nssid=sim-mlo\n",
		"BSS " + alternate:         "bssid=" + alternate + "\nfreq=2437\nssid=sim-mlo\n",
	}
	ctrl := repairControlFixture(t, replies)
	if err := exactRepairProfile(ctrl, "0", "sim-mlo", "any"); err != nil {
		t.Fatal(err)
	}
	link := "Connected to 02:00:00:00:00:00 (on mld0)\n\tLink 0 BSSID " + bssid + "\n\tfreq: 2412.0\n"
	if got, err := repairTargetBSSID(ctrl, link, "sim-mlo", ""); err != nil || got != bssid {
		t.Fatalf("target=%q err=%v", got, err)
	}
	if got, err := repairTargetBSSID(ctrl, strings.Replace(link, "2412.0", "0.0", 1), "sim-mlo", ""); err == nil || got != "" {
		t.Fatalf("stale link accepted: target=%q err=%v", got, err)
	}
	paired := link + "\tLink 1 BSSID " + alternate + "\n\tfreq: 2437.0\n"
	if got, err := repairTargetBSSID(ctrl, paired, "sim-mlo", bssid); err != nil || got != alternate {
		t.Fatalf("bounded retry did not choose other member: target=%q err=%v", got, err)
	}
}

func TestPrimaryRepairRejectsMultipleOrUnpinnedCurrentProfiles(t *testing.T) {
	for _, list := range []string{
		"network id / ssid / bssid / flags\n0\tsim-mlo\tany\t[CURRENT]\n1\tguest\tany\t\n",
		"network id / ssid / bssid / flags\n0\tsim-mlo\tany\t\n",
		"network id / ssid / bssid / flags\n0\tother\tany\t[CURRENT]\n",
	} {
		ctrl := repairControlFixture(t, map[string]string{"LIST_NETWORKS": list})
		if err := exactRepairProfile(ctrl, "0", "sim-mlo", "any"); err == nil {
			t.Fatalf("unsafe profile accepted: %q", list)
		}
		ctrl.Close()
	}
}
