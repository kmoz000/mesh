//go:build linux

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wantasticmesh/internal/nl80211"
)

func TestRenderRootAPConfig(t *testing.T) {
	cfg, err := renderRootAPConfig(rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, 0, false, false}, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"interface=wmbh0", "driver=nl80211", "ctrl_interface=/var/run/hostapd-wifi2",
		"bridge=br-lan", "ssid=wmesh-bh", "hw_mode=a", "channel=129", "op_class=134",
		"ieee80211n=1", "ieee80211ac=1", "ieee80211ax=1", "ieee80211be=1",
		"eht_oper_chwidth=2", "eht_oper_centr_freq_seg0_idx=143", "wmm_enabled=1",
		"wpa=2", "wpa_key_mgmt=SAE", "sae_password=" + strings.Repeat("a", 64),
		"sae_pwe=2", "ieee80211w=2", "wpa_pairwise=CCMP", "",
	}, "\n")
	if cfg != want {
		t.Fatalf("rendered config differs from successful T2 profile")
	}
	for _, bad := range []rootAPConfig{
		{"ath21", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, 0, false, false},
		{"wmbh0", "br-lan", "x\nkey=evil", "wifi2", "6g", 129, 143, 0, false, false},
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 0, 143, 0, false, false},
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "5g", 129, 143, 0, false, false},
	} {
		if _, err := renderRootAPConfig(bad, strings.Repeat("a", 64)); err == nil {
			t.Fatalf("accepted invalid config: %+v", bad)
		}
	}
}

func TestRenderRootAP320OptIn(t *testing.T) {
	secret := strings.Repeat("a", 64)
	base := rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 159, 320, false, false}
	config, err := renderRootAPConfig(base, secret)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"channel=129\n", "op_class=137\n", "ieee80211be=1\n",
		"eht_oper_centr_freq_seg0_idx=159\n", "wpa_key_mgmt=SAE\n",
	} {
		if !strings.Contains(config, line) {
			t.Fatalf("320 MHz profile missing %q", line)
		}
	}
	if strings.Contains(config, "op_class=134") || strings.Contains(config, "eht_oper_chwidth=") {
		t.Fatal("320 MHz profile retained 160 MHz width directive")
	}
	for control := 129; control <= 189; control += 4 {
		if !validRootAP320Channel(control, 159) {
			t.Fatalf("rejected primary channel %d within center-159 block", control)
		}
	}
	if validRootAP320Channel(125, 159) || validRootAP320Channel(193, 159) {
		t.Fatal("accepted a primary outside the center-159 block")
	}
	// Class 137 permits either overlapping 320 MHz channelization for
	// primary 129: center 127 or center 159. The operator chooses one.
	base.Center = 127
	if _, err := renderRootAPConfig(base, secret); err != nil {
		t.Fatalf("rejected alternate 320 MHz center for primary 129: %v", err)
	}
	for _, bad := range []rootAPConfig{
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, 320, false, false}, // 160 MHz center
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 125, 159, 320, false, false}, // outside segment
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 31, 320, false, false},  // wrong segment
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 128, 159, 320, false, false}, // not 20 MHz primary
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 159, 160, false, false}, // width/center mismatch
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 159, 80, false, false},  // unsupported width
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 149, 155, 320, false, false}, // not 6 GHz
	} {
		if _, err := renderRootAPConfig(bad, secret); err == nil {
			t.Fatalf("accepted invalid width/channel/center: %+v", bad)
		}
	}
}

func TestRenderRootAPConfigWDSOptIn(t *testing.T) {
	c := rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, 0, true, false}
	config, err := renderRootAPConfig(c, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config, "bridge=br-lan\nwds_sta=1\nwds_bridge=br-lan\nssid=wmesh-bh\n") {
		t.Fatalf("missing WDS bridge directives in rendered config")
	}
	if strings.Count(config, "wds_sta=1") != 1 || strings.Count(config, "wds_bridge=br-lan") != 1 {
		t.Fatalf("duplicate WDS directives")
	}
	c.Bridge = "br-lan\nwds_bridge=evil"
	if _, err := renderRootAPConfig(c, strings.Repeat("a", 64)); err == nil {
		t.Fatal("accepted injected WDS bridge")
	}
}

func TestRenderRootAPConfigMultiAPBackhaulOptIn(t *testing.T) {
	c := rootAPConfig{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 149, 155, 0, true, true}
	config, err := renderRootAPConfig(c, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config, "wds_sta=1\nwds_bridge=br-lan\nmulti_ap=1\n") {
		t.Fatalf("missing Multi-AP backhaul directives")
	}
	if strings.Count(config, "multi_ap=1") != 1 {
		t.Fatal("duplicate Multi-AP directive")
	}
	c.WDS = false
	if _, err := renderRootAPConfig(c, strings.Repeat("a", 64)); err == nil {
		t.Fatal("accepted Multi-AP without WDS")
	}
	c.MultiAPBackhaul = false
	config, err = renderRootAPConfig(c, strings.Repeat("a", 64))
	if err != nil || strings.Contains(config, "multi_ap=") {
		t.Fatal("Multi-AP enabled by default")
	}
}

func TestRenderRootAP5GHzFallbackProfile(t *testing.T) {
	for _, tc := range []struct {
		channel int
		offset  string
	}{
		{149, "[HT40+]"},
		{153, "[HT40-]"},
		{157, "[HT40+]"},
		{161, "[HT40-]"},
	} {
		t.Run(fmt.Sprintf("channel%d", tc.channel), func(t *testing.T) {
			c := rootAPConfig{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", tc.channel, 155, 0, false, false}
			config, err := renderRootAPConfig(c, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range []string{
				"interface=wmbh1\n", "ctrl_interface=/var/run/hostapd-wifi1\n",
				fmt.Sprintf("channel=%d\n", tc.channel), "ht_capab=" + tc.offset + "\n",
				"eht_oper_chwidth=1\n", "eht_oper_centr_freq_seg0_idx=155\n",
				"wpa_key_mgmt=SAE\n", "sae_pwe=2\n", "ieee80211w=2\n",
			} {
				if !strings.Contains(config, line) {
					t.Fatalf("5 GHz fallback profile missing %q", line)
				}
			}
			if strings.Count(config, "ht_capab=") != 1 || strings.Contains(config, "op_class=134") || strings.Contains(config, "eht_oper_chwidth=2") {
				t.Fatal("unexpected radio settings in 5 GHz fallback profile")
			}
		})
	}
	for _, bad := range []rootAPConfig{
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 129, 143, 0, false, false},
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 149, 143, 0, false, false},
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "7g", 149, 155, 0, false, false},
	} {
		if _, err := renderRootAPConfig(bad, strings.Repeat("a", 64)); err == nil {
			t.Fatalf("accepted invalid band/channel combination: %+v", bad)
		}
	}
}

func TestRootAPRenderPrivateAndNoSecretInError(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "wmeshd-root-ap-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	secret := strings.Repeat("b", 64)
	key := filepath.Join(dir, "sae")
	out := filepath.Join(dir, "hostapd.conf")
	if err := os.WriteFile(key, []byte(secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		// CI's unprivileged runner cannot create a root-owned SAE file. The
		// production reader must reject its otherwise private 0600 file, and
		// the failed CLI must leave an existing output untouched.
		err := rootAPRender([]string{"-sae-file", key, "-output", out})
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("nonroot SAE file was accepted or secret leaked: %v", err)
		}
		if data, err := os.ReadFile(out); err != nil || string(data) != "old" {
			t.Fatalf("rejected SAE file changed output: %v", err)
		}
		// Test the private atomic writer independently of the root-only
		// reader; renderRootAPConfig and its WDS/5 GHz variants have their own
		// profile tests above.
		config, err := renderRootAPConfig(rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, 0, false, false}, secret)
		if err != nil {
			t.Fatal(err)
		}
		if err := writePrivateAtomic(out, []byte(config)); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(out)
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("private output mode: %v", err)
		}
		if data, err := os.ReadFile(out); err != nil || !strings.Contains(string(data), "sae_password="+secret+"\n") {
			t.Fatalf("private output content: %v", err)
		}
		if err := os.Chmod(key, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readRootAPSAEFile(key); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("unsafe secret file error: %v", err)
		}
		return
	}
	if err := rootAPRender([]string{"-sae-file", key, "-output", out}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0600 {
		t.Fatalf("output mode %o", st.Mode().Perm())
	}
	data, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "sae_password="+secret+"\n") {
		t.Fatalf("wrong rendered config: %v", err)
	}
	if strings.Contains(string(data), "wds_sta=") {
		t.Fatal("WDS enabled by default")
	}
	if err := rootAPRender([]string{"-sae-file", key, "-output", out, "-wds"}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "wds_sta=1\nwds_bridge=br-lan\n") {
		t.Fatalf("WDS CLI option not rendered: %v", err)
	}
	if err := rootAPRender([]string{"-sae-file", key, "-output", out, "-if", "wmbh1", "-radio", "wifi1", "-band", "5g", "-channel", "149", "-center", "155"}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "interface=wmbh1\n") ||
		!strings.Contains(string(data), "ht_capab=[HT40+]\n") ||
		!strings.Contains(string(data), "eht_oper_chwidth=1\neht_oper_centr_freq_seg0_idx=155\n") {
		t.Fatalf("5 GHz CLI profile not rendered: %v", err)
	}
	if err := rootAPRender([]string{"-sae-file", key, "-output", out, "-width", "320", "-center", "159"}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "op_class=137\n") ||
		!strings.Contains(string(data), "eht_oper_centr_freq_seg0_idx=159\n") {
		t.Fatalf("320 MHz CLI profile not rendered: %v", err)
	}
	if err := rootAPRender([]string{"-sae-file", key, "-output", out, "-width", "320"}); err == nil {
		t.Fatal("accepted 320 MHz with the default 160 MHz center")
	}
	if next, err := os.ReadFile(out); err != nil || string(next) != string(data) {
		t.Fatalf("failed 320 MHz render changed prior config: %v", err)
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readRootAPSAEFile(key); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("unsafe secret file error: %v", err)
	}
}

func TestNumericQSDKRootAPNamesAndProfile(t *testing.T) {
	for _, name := range []string{"ath0", "ath4", "ath9", "ath10", "ath31"} {
		if !isQSDKWDSAPName(name) {
			t.Errorf("rejected %s", name)
		}
	}
	for _, name := range []string{"ath", "ath04", "ath-1", "ath+5", "ath32", "ath5.sta1", "auto-ath", "ath9999999999999999999999"} {
		if isQSDKWDSAPName(name) {
			t.Errorf("accepted %s", name)
		}
	}
	list := numericAPCandidates("ath15")
	if len(list) != 28 || list[0] != "ath15" || list[1] != "ath4" || list[27] != "ath31" {
		t.Fatalf("wrong retained-name order: %v", list)
	}
	seen := map[string]bool{}
	for _, name := range list {
		if seen[name] {
			t.Fatalf("duplicate candidate %s", name)
		}
		seen[name] = true
	}
	c := rootAPConfig{"ath15", "br-lan", "wmesh-bh", "wifi1", "5g", 149, 155, 80, true, true}
	config, err := renderRootAPConfig(c, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"op_class=128\n", "vht_oper_chwidth=1\n", "vht_oper_centr_freq_seg0_idx=155\n", "he_oper_chwidth=1\n", "he_oper_centr_freq_seg0_idx=155\n", "interface=ath15\n", "wds_sta=1\n", "wds_bridge=br-lan\n", "multi_ap=1\n", "sae_pwe=1\n", "rsn_pairwise=CCMP\n", "ieee80211w=2\n"} {
		if !strings.Contains(config, expected) {
			t.Errorf("missing %q", expected)
		}
	}
	c.WDS = false
	if _, err := renderRootAPConfig(c, strings.Repeat("a", 64)); err == nil {
		t.Fatal("numeric AP without WDS accepted")
	}
}

func TestNumericQSDKAPKernelReceiptRejectsReplacement(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "ath4")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../ieee80211/phy2", filepath.Join(path, "phy80211")); err != nil {
		t.Fatal(err)
	}
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("ifindex", "77\n")
	write("address", "02:12:34:56:78:90\n")
	mac := [6]byte{2, 0x12, 0x34, 0x56, 0x78, 0x90}
	iface := nl80211.Interface{Name: "ath4", Ifindex: 77, Wiphy: 2}
	if !rootAPReceiptMatches(root, iface, mac) {
		t.Fatal("exact device receipt refused")
	}
	write("ifindex", "78\n")
	if rootAPReceiptMatches(root, iface, mac) {
		t.Fatal("same name, MAC and phy with replacement ifindex accepted")
	}
	write("ifindex", "77\n")
	write("address", "02:12:34:56:78:91\n")
	if rootAPReceiptMatches(root, iface, mac) {
		t.Fatal("replacement MAC accepted")
	}
}

func TestNumericQSDKRootAPRejectsExistingPeerMAC(t *testing.T) {
	mac := [6]byte{2, 1, 2, 3, 4, 5}
	devices := []net.Interface{{Index: 31, HardwareAddr: mac[:]}, {Index: 14, HardwareAddr: net.HardwareAddr{2, 1, 2, 3, 4, 6}}}
	if !uniqueRootAPMAC(31, mac, devices) {
		t.Fatal("own AP MAC counted as duplicate")
	}
	devices[1].HardwareAddr = mac[:]
	if uniqueRootAPMAC(31, mac, devices) {
		t.Fatal("existing vendor MAC collision accepted")
	}
}

func TestNumericAPShutdownRemovesOnlyExactGeneratedFiles(t *testing.T) {
	const config = "interface=ath4\nsae_password=test-only\n"
	iface := nl80211.Interface{Name: "ath4", Wiphy: 2, Ifindex: 77}
	mac := [6]byte{2, 1, 2, 3, 4, 5}
	for _, scenario := range []string{"owned", "foreign_config", "copied_config", "edited_config", "replaced_owner", "replaced_index", "foreign_extra", "other_lock", "foreign_ready"} {
		t.Run(scenario, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "wmeshd-root-ap-ath4")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			held, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			write := func(name, value string) {
				t.Helper()
				if err := writePrivateAtomic(filepath.Join(dir, name), []byte(value)); err != nil {
					t.Fatal(err)
				}
			}
			for name, value := range map[string]string{"owner": "phy2:ath4\n", "ifindex": "77\n", "mac": "02:01:02:03:04:05\n", "qsdk-ready": "77\n"} {
				write(name, value)
			}
			path := filepath.Join(dir, "hostapd.conf")
			if err := writeAPFile(path, []byte(config), "77"); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "foreign_config":
				write("hostapd.conf", "foreign\n")
			case "copied_config":
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				write("hostapd.conf", string(raw))
			case "edited_config":
				f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteString("beacon_int=101\n"); err != nil {
					t.Fatal(err)
				}
				f.Close()
			case "replaced_owner":
				write("owner", "phy3:ath4\n")
			case "replaced_index":
				write("ifindex", "78\n")
			case "foreign_extra":
				write("operator-state", "kept\n")
			case "foreign_ready":
				write("qsdk-ready", "78\n")
			case "other_lock":
				other, err := os.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer other.Close()
				if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
					t.Fatal(err)
				}
			}
			cleanupNumericAPFiles(dir, held, iface, mac)
			entries, err := os.ReadDir(dir)
			if scenario == "owned" {
				if !os.IsNotExist(err) {
					t.Fatalf("owned directory was retained: %v %v", entries, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "foreign_config", "copied_config", "edited_config":
				if len(entries) != 1 || entries[0].Name() != "hostapd.conf" {
					t.Fatalf("wrong residual files: %v", entries)
				}
			case "foreign_extra", "foreign_ready":
				want := "operator-state"
				if scenario == "foreign_ready" {
					want = "qsdk-ready"
				}
				if len(entries) != 1 || entries[0].Name() != want {
					t.Fatalf("wrong residual files: %v", entries)
				}
			default:
				if len(entries) != 5 {
					t.Fatalf("another owner's files were changed: %v", entries)
				}
			}
		})
	}
}

func TestRootAP2GHzNativeHT20(t *testing.T) {
	base := rootAPConfig{Interface: "ath4", Radio: "wifi0", Band: "2g", Bridge: "br-c", SSID: "secure", Channel: 11, Center: 11, WidthMHz: 20, WDS: true}
	for _, multi := range []bool{false, true} {
		cfg := base
		cfg.MultiAPBackhaul = multi
		out, err := renderRootAPConfig(cfg, strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range []string{"hw_mode=g", "channel=11", "ieee80211n=1", "wds_sta=1", "wds_bridge=br-c", "wpa_key_mgmt=SAE", "sae_pwe=1", "ieee80211w=2", "rsn_pairwise=CCMP"} {
			if !strings.Contains(out, "\n"+line+"\n") {
				t.Fatalf("missing %s", line)
			}
		}
		if strings.Contains(out, "HT40") || strings.Contains(out, "ieee80211ac") || strings.Contains(out, "eht_oper") || strings.Contains(out, "multi_ap=1") != multi {
			t.Fatal("unexpected 2.4 GHz capability settings")
		}
	}
	for _, change := range []func(*rootAPConfig){
		func(c *rootAPConfig) { c.Center = 7 }, func(c *rootAPConfig) { c.Channel = 14; c.Center = 14 },
		func(c *rootAPConfig) { c.WidthMHz = 40 }, func(c *rootAPConfig) { c.Interface = "wmbh0" }, func(c *rootAPConfig) { c.WDS = false },
	} {
		c := base
		change(&c)
		if _, err := renderRootAPConfig(c, strings.Repeat("b", 64)); err == nil {
			t.Fatal(c)
		}
	}
}
