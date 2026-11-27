package backhaul

import (
	"strings"
	"testing"
)

func TestInterfaceAddCmd(t *testing.T) {
	got := interfaceAddCmd("ath2", "/var/run/wpa_supplicant")
	want := "INTERFACE_ADD ath2\t\tnl80211\t/var/run/wpa_supplicant"
	if got != want {
		t.Fatalf("interfaceAddCmd:\n got %q\nwant %q", got, want)
	}
	// Exactly four TAB-separated fields after the verb (ifname, empty-config,
	// driver, ctrl-dir) — an empty config field must be preserved, not dropped.
	fields := strings.Split(strings.TrimPrefix(got, "INTERFACE_ADD "), "\t")
	if len(fields) != 4 || fields[1] != "" {
		t.Fatalf("bad field layout %q -> %v", got, fields)
	}
}

func TestNetCommandsFullAndMinimal(t *testing.T) {
	full := netCommands(Config{
		SSID: "wmesh-bh", SAEPassword: "deadbeef",
		BSSID: "02:00:5e:10:00:01", ScanFreqMHz: 6595,
	}, "0")
	joined := strings.Join(full, "\n")
	for _, must := range []string{
		`SET_NETWORK 0 ssid "wmesh-bh"`,
		`SET_NETWORK 0 key_mgmt SAE`,
		`SET_NETWORK 0 sae_password "deadbeef"`,
		`SET_NETWORK 0 ieee80211w 2`,
		`SET_NETWORK 0 bssid 02:00:5e:10:00:01`,
		`SET_NETWORK 0 scan_freq 6595`,
		`SET_NETWORK 0 freq_list 6595`,
		`ENABLE_NETWORK 0`,
	} {
		if !strings.Contains(joined, must) {
			t.Errorf("full sequence missing %q\n%s", must, joined)
		}
	}
	// ENABLE_NETWORK must be last so configuration is complete before the join.
	if full[len(full)-1] != "ENABLE_NETWORK 0" {
		t.Errorf("ENABLE_NETWORK must be last, got %q", full[len(full)-1])
	}

	// Minimal: no bssid, no freq -> those lines absent, core ones present.
	min := strings.Join(netCommands(Config{SSID: "x", SAEPassword: "y"}, "3"), "\n")
	if strings.Contains(min, "bssid") || strings.Contains(min, "scan_freq") {
		t.Errorf("minimal sequence leaked optional params:\n%s", min)
	}
	if !strings.Contains(min, `SET_NETWORK 3 key_mgmt SAE`) {
		t.Errorf("minimal sequence missing core SAE line:\n%s", min)
	}
}

func TestNetCommandsMultiAPBackhaulOptIn(t *testing.T) {
	cfg := Config{SSID: "wmesh-bh", SAEPassword: "deadbeef", FourAddr: true, MultiAPBackhaul: true}
	cmds := netCommands(cfg, "7")
	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, "SET_NETWORK 7 multi_ap_backhaul_sta 1\n") {
		t.Fatal("missing Multi-AP backhaul STA setting")
	}
	if cmds[len(cmds)-1] != "ENABLE_NETWORK 7" {
		t.Fatal("Multi-AP setting must precede network enable")
	}
	cfg.MultiAPBackhaul = false
	if strings.Contains(strings.Join(netCommands(cfg, "7"), "\n"), "multi_ap_backhaul_sta") {
		t.Fatal("Multi-AP enabled by default")
	}
}

func TestNetIDFromReply(t *testing.T) {
	cases := map[string]string{
		"0\n":             "0",
		"  12 \n":         "12",
		"3":               "3",
		"FAIL\n":          "",
		"":                "",
		"UNKNOWN COMMAND": "",
		"0\nextra":        "0",
	}
	for in, want := range cases {
		if got := netIDFromReply(in); got != want {
			t.Errorf("netIDFromReply(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStatusParsing(t *testing.T) {
	st := "bssid=02:00:5e:10:00:01\nfreq=6595\nssid=wmesh-bh\nwpa_state=COMPLETED\nkey_mgmt=SAE\n"
	if !statusComplete(st) {
		t.Error("statusComplete should be true for COMPLETED")
	}
	if got := statusField(st, "bssid"); got != "02:00:5e:10:00:01" {
		t.Errorf("bssid field = %q", got)
	}
	if got := statusField(st, "freq"); got != "6595" {
		t.Errorf("freq field = %q", got)
	}
	if statusField(st, "missing") != "" {
		t.Error("absent field should be empty")
	}
	if statusComplete("wpa_state=SCANNING\n") {
		t.Error("SCANNING must not count as complete")
	}
}

func TestStatusMatchesConfiguredBackhaul(t *testing.T) {
	cfg := Config{SSID: "wmesh-bh", BSSID: "02:00:5e:10:00:01", ScanFreqMHz: 6595}
	good := "bssid=02:00:5e:10:00:01\nfreq=6595\nssid=wmesh-bh\nwpa_state=COMPLETED\n"
	if !statusMatches(cfg, good) {
		t.Fatal("expected active configured backhaul to match")
	}
	for name, status := range map[string]string{
		"ssid":    "bssid=02:00:5e:10:00:01\nfreq=6595\nssid=other\nwpa_state=COMPLETED\n",
		"bssid":   "bssid=02:00:5e:10:00:02\nfreq=6595\nssid=wmesh-bh\nwpa_state=COMPLETED\n",
		"channel": "bssid=02:00:5e:10:00:01\nfreq=5975\nssid=wmesh-bh\nwpa_state=COMPLETED\n",
		"state":   "bssid=02:00:5e:10:00:01\nfreq=6595\nssid=wmesh-bh\nwpa_state=SCANNING\n",
	} {
		t.Run(name, func(t *testing.T) {
			if statusMatches(cfg, status) {
				t.Fatalf("unexpected match for %s status", name)
			}
		})
	}
}

func TestParseMAC(t *testing.T) {
	mac, ok := parseMAC("02:00:5e:10:00:01")
	if !ok || mac != [6]byte{0x02, 0x00, 0x5e, 0x10, 0x00, 0x01} {
		t.Fatalf("parseMAC good input failed: %v ok=%v", mac, ok)
	}
	for _, bad := range []string{"", "02:03", "zz:03:7f:12:cd:ce", "02-03-7f-12-cd-ce"} {
		if _, ok := parseMAC(bad); ok {
			t.Errorf("parseMAC(%q) should fail", bad)
		}
	}
}

func TestStatusReconnecting(t *testing.T) {
	for state, want := range map[string]bool{
		"SCANNING": true, "AUTHENTICATING": true, "ASSOCIATING": true, "4WAY_HANDSHAKE": true,
		"COMPLETED": false, "DISCONNECTED": false, "INACTIVE": false, "INTERFACE_DISABLED": false, "": false,
	} {
		if got := statusReconnecting("bssid=02:00:00:00:00:01\nwpa_state=" + state + "\n"); got != want {
			t.Errorf("wpa_state=%q: reconnecting=%v want %v", state, got, want)
		}
	}
}

func TestObserveStatusForOrphanTakeover(t *testing.T) {
	cfg := Config{SSID: "new-bh", BSSID: "02:00:00:00:00:02"}
	for _, tc := range []struct {
		state, ssid                                          string
		associated, scanning, reconnecting, matches, wantErr bool
	}{
		{"SCANNING", "old-bh", false, true, true, false, false},
		{"DISCONNECTED", "old-bh", false, false, false, false, false},
		{"AUTHENTICATING", "new-bh", false, false, true, false, false},
		{"COMPLETED", "old-bh", true, false, false, false, false},
		{"COMPLETED", "new-bh", true, false, false, true, false},
		{"", "", false, false, false, false, true},
		{"UNKNOWN", "", false, false, false, false, true},
	} {
		t.Run(tc.state+"/"+tc.ssid, func(t *testing.T) {
			status := "wpa_state=" + tc.state + "\nssid=" + tc.ssid + "\nbssid=02:00:00:00:00:02\n"
			got, err := observeStatus(cfg, status)
			if (err != nil) != tc.wantErr {
				t.Fatalf("observe err=%v wantErr=%t", err, tc.wantErr)
			}
			if err == nil && (got.Associated != tc.associated || got.Scanning != tc.scanning ||
				got.Reconnecting != tc.reconnecting || got.Matches != tc.matches) {
				t.Fatalf("status=%+v; want associated=%t scanning=%t reconnecting=%t matches=%t",
					got, tc.associated, tc.scanning, tc.reconnecting, tc.matches)
			}
		})
	}
}

func TestScanResultsHave(t *testing.T) {
	res := "bssid / frequency / signal level / flags / ssid\n02:03:7f:12:56:56\t5955\t-51\t[WPA2-EAP-SHA256-CCMP][ESS]\tguest\n02:03:7f:12:56:57\t5955\t-51\t[WPA2-SAE-CCMP][SAE-H2E][ESS]\twmesh-mlo\n"
	if !scanResultsHave(res, "wmesh-mlo") || scanResultsHave(res, "wmesh") || scanResultsHave("", "wmesh-mlo") {
		t.Error("scan results must match the whole SSID field only")
	}
}

func TestMLOPromotionNeedsFreshBSSOnConfiguredFrequency(t *testing.T) {
	res := "bssid / frequency / signal level / flags / ssid\n02:03:7f:12:42:45\t6595\t-42\t[WPA2-SAE-CCMP][ESS]\twmesh-mlo\n"
	rows := scanResultRows(res, "wmesh-mlo", []int{6595, 5955})
	if len(rows) != 1 {
		t.Fatalf("matching rows=%d want 1", len(rows))
	}
	if len(scanResultRows(res, "wmesh-mlo", []int{5180})) != 0 {
		t.Fatal("wrong-frequency BSS passed scan filter")
	}
	crowded := res +
		"02:03:7f:12:42:46\t6595\t-43\t[SAE]\twmesh-mlo\n" +
		"02:03:7f:12:42:47\t6595\t-44\t[SAE]\twmesh-mlo\n" +
		"02:03:7f:12:42:48\t6595\t-45\t[SAE]\twmesh-mlo\n" +
		"02:03:7f:12:42:49\t6595\t-46\t[SAE]\twmesh-mlo\n"
	if got := len(scanResultRows(crowded, "wmesh-mlo", []int{6595})); got != maxMLOScanBSS {
		t.Fatalf("BSS queries bounded at %d, got %d", maxMLOScanBSS, got)
	}
	base := "bssid=02:03:7f:12:42:45\nfreq=6595\nssid=wmesh-mlo\n"
	for _, tc := range []struct {
		name   string
		detail string
		fresh  bool
	}{
		{"fresh", base + "age=2\n", true},
		{"stale cache", base + "age=140\n", false},
		{"missing age", base, false},
		{"bad age", base + "age=unknown\n", false},
		{"wrong BSSID", "bssid=02:03:7f:12:42:46\nfreq=6595\nssid=wmesh-mlo\nage=1\n", false},
		{"wrong frequency", "bssid=02:03:7f:12:42:45\nfreq=5955\nssid=wmesh-mlo\nage=1\n", false},
		{"wrong SSID", "bssid=02:03:7f:12:42:45\nfreq=6595\nssid=other\nage=1\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := bssFresh(tc.detail, rows[0], "wmesh-mlo", 5); got != tc.fresh {
				t.Fatalf("fresh=%t want %t", got, tc.fresh)
			}
		})
	}
}
