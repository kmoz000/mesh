//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderRootAPConfig(t *testing.T) {
	cfg, err := renderRootAPConfig(rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, false, false}, strings.Repeat("a", 64))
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
		{"ath21", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, false, false},
		{"wmbh0", "br-lan", "x\nkey=evil", "wifi2", "6g", 129, 143, false, false},
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 0, 143, false, false},
		{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "5g", 129, 143, false, false},
	} {
		if _, err := renderRootAPConfig(bad, strings.Repeat("a", 64)); err == nil {
			t.Fatalf("accepted invalid config: %+v", bad)
		}
	}
}

func TestRenderRootAPConfigWDSOptIn(t *testing.T) {
	c := rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, true, false}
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
	c := rootAPConfig{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 149, 155, true, true}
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
			c := rootAPConfig{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", tc.channel, 155, false, false}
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
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 129, 143, false, false},
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "5g", 149, 143, false, false},
		{"wmbh1", "br-lan", "wmesh-bh", "wifi1", "7g", 149, 155, false, false},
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
		config, err := renderRootAPConfig(rootAPConfig{"wmbh0", "br-lan", "wmesh-bh", "wifi2", "6g", 129, 143, false, false}, secret)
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
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readRootAPSAEFile(key); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("unsafe secret file error: %v", err)
	}
}
