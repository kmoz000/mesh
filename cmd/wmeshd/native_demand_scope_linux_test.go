//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wantasticmesh/internal/nl80211"
)

func TestNativeDemandAllocationRequiresExactLocalPeerAndRadio(t *testing.T) {
	root := t.TempDir()
	put := func(name, data string) {
		t.Helper()
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir := "sys/kernel/debug/tdma_radio/wifi1/"
	stats := "vap count: 2\nround ms: 64\ngroup id map: 0x1\n--------------group 0----------------\nlimit_mbps: 30 Mbps\nSTA[06:03:7f:12:46:46] BSSID[0e:03:7f:12:41:41]:\nactive: 1\nlimit_mbps: 30 Mbps"
	put(dir+"cfg", "tdma switch[0/1]: 1\ngroup policy[0-1]: 0\nlimit speed[1~10240]: 30 Mbps\ntime slot[1~64]: 64 ms\nguard[0~10]: 0 ms\ntime slot cnt[1~1000]: 1000")
	put(dir+"stats", stats)
	put("tmp/sysinfo/board_name", "qcom,ipq9574-ap-al02-c4")
	put("etc/openwrt_version", "r0+12862-9cb0f0101bca")
	put("etc/img_version", "manufacturer:Skynet\nversion:1.3.4\nmodel:v6990\nenv:Release")
	put("sys/class/net/cap0/ifindex", "88")
	put("sys/class/net/cap0/address", "0e:03:7f:12:41:41")
	put("sys/class/net/cap0/parent", "wifi1")
	put("sys/class/net/cap0/phy80211/index", "2")
	put("sys/class/net/wifi1/phy80211/index", "2")
	ap := nl80211.Interface{Name: "cap0", Ifindex: 88, Wiphy: 2, Type: nl80211.InterfaceTypeAP, HaveFreq: true, FreqMHz: 5745, WidthMHz: 80}
	peer := [6]byte{6, 3, 127, 18, 70, 70}
	check := func(want uint32, match bool) {
		t.Helper()
		limit, got := nativeDemandAllocation(root, ap, peer)
		if limit != want || got != match {
			t.Fatalf("limit and match = %d, %v; want %d, %v", limit, got, want, match)
		}
	}
	check(30, true)
	ap.WidthMHz = 40
	check(30, false)
	ap.WidthMHz = 80
	put(dir+"stats", strings.Replace(stats, "active: 1\nlimit_mbps: 30", "active: 1\nlimit_mbps: 15", 1))
	check(15, false)
	put(dir+"stats", strings.Replace(stats, "0e:03:7f:12:41:41", "0e:03:7f:12:41:42", 1))
	check(0, false)
	put(dir+"stats", stats+"\n"+stats[strings.Index(stats, "STA["):])
	check(0, false)
	put(dir+"stats", stats)
	put("sys/class/net/wifi1/phy80211/index", "3")
	check(0, false)
}
