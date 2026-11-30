//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/qsdk/tdma"
)

// Read the local QSDK allocation for exactly this AP/peer pair. Multiple VAPs
// can share a PHY, so a matching radio-wide limit alone cannot identify it.
func nativeDemandAllocation(root string, ap nl80211.Interface, peer [6]byte) (limit uint32, matches bool) {
	if ap.Type != nl80211.InterfaceTypeAP || ap.Ifindex <= 0 || ap.Wiphy < 0 || ap.Name == "" ||
		ap.Name == "." || ap.Name == ".." || ap.Name != filepath.Base(ap.Name) || peer == [6]byte{} || peer[0]&1 != 0 {
		return 0, false
	}
	netRoot := filepath.Join(root, "sys/class/net")
	vap := filepath.Join(netRoot, ap.Name)
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(data))
	}
	radio := read(filepath.Join(vap, "parent"))
	bssid := read(filepath.Join(vap, "address"))
	mac, err := net.ParseMAC(bssid)
	if !qsdkRadio.MatchString(radio) || err != nil || len(mac) != 6 || mac[0]&1 != 0 ||
		bssid == "00:00:00:00:00:00" || mac.String() != bssid {
		return 0, false
	}
	identityMatches := func() bool {
		phy := strconv.Itoa(ap.Wiphy)
		return read(filepath.Join(vap, "ifindex")) == strconv.Itoa(ap.Ifindex) &&
			read(filepath.Join(vap, "phy80211/index")) == phy &&
			read(filepath.Join(netRoot, radio, "phy80211/index")) == phy &&
			read(filepath.Join(vap, "parent")) == radio && read(filepath.Join(vap, "address")) == bssid
	}
	if !identityMatches() {
		return 0, false
	}
	dir := filepath.Join(root, "sys/kernel/debug/tdma_radio")
	snap, err := tdma.ReadRadio(dir, radio)
	if err != nil || !snap.Config.Enabled || !identityMatches() {
		return 0, false
	}
	// The sampled profile used a single ungrouped allocation. Unknown or
	// ambiguous group semantics cannot qualify the model on another device.
	if snap.Config.GroupPolicy != 0 || len(snap.Stats.Groups) != 1 || snap.Stats.GroupIDMap != 1 {
		return 0, false
	}
	group := snap.Stats.Groups[0]
	if group.ID != 0 || !group.HaveLimitMbps || group.LimitMbps == 0 {
		return 0, false
	}
	peerMAC := net.HardwareAddr(peer[:]).String()
	for _, sta := range snap.Stats.Stations {
		if sta.MAC != peerMAC || sta.BSSID != bssid {
			continue
		}
		if limit != 0 || !sta.Active || sta.GroupID != group.ID || !sta.HaveLimitMbps || sta.LimitMbps == 0 {
			return 0, false
		}
		limit = min(uint32(snap.Config.LimitMbps), group.LimitMbps, sta.LimitMbps)
	}
	if limit == 0 {
		return 0, false
	}
	confirmed, err := tdma.ParseConfig(read(filepath.Join(dir, radio, "cfg")))
	if err != nil || confirmed != snap.Config {
		return 0, false
	}
	measured := tdma.Config{Enabled: true, LimitMbps: 30, SlotMS: 64, SlotCount: 1000}
	matches = ap.HaveFreq && ap.FreqMHz == 5745 && ap.WidthMHz == 80 && snap.Config == measured &&
		len(snap.Stats.Stations) == 1 && limit == 30 && group.LimitMbps == 30 && snap.Stats.Stations[0].LimitMbps == 30 &&
		read(filepath.Join(root, "tmp/sysinfo/board_name")) == "qcom,ipq9574-ap-al02-c4" &&
		read(filepath.Join(root, "etc/openwrt_version")) == "r0+12862-9cb0f0101bca" &&
		read(filepath.Join(root, "etc/img_version")) == "manufacturer:Skynet\nversion:1.3.4\nmodel:v6990\nenv:Release"
	return limit, matches
}
