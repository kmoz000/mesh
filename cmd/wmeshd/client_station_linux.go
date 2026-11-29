//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/steering"
)

// clientStationReadback is local AP evidence only. It is not a target-BSS
// reachability or client-roaming authorization receipt.
type clientStationReadback struct {
	Source       string    `json:"source"`
	BootID       string    `json:"boot_id"`
	Socket       string    `json:"socket"`
	Interface    string    `json:"interface"`
	Ifindex      int       `json:"ifindex"`
	StationMAC   string    `json:"station_mac"`
	BSSID        string    `json:"bssid"`
	SSID         string    `json:"ssid"`
	APAKM        string    `json:"ap_akm"`
	APPMF        uint8     `json:"ap_pmf"`
	FrequencyMHz int       `json:"frequency_mhz"`
	ObservedAt   time.Time `json:"observed_at"`
	Associated   bool      `json:"associated"`
}

func runClientStation(args []string) error {
	fs := flag.NewFlagSet("client-station", flag.ContinueOnError)
	iface := fs.String("interface", "", "local client AP interface")
	socket := fs.String("socket", "", "exact local hostapd BSS socket")
	station := fs.String("station", "", "exact client station MAC")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *iface == "" || *socket == "" || *station == "" ||
		strings.ContainsAny(*iface, "/ \t\r\n") || filepath.Base(*socket) != *iface {
		return errors.New("client-station requires exact interface, socket and station")
	}
	mac, err := net.ParseMAC(*station)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 {
		return errors.New("invalid client station MAC")
	}
	info, err := os.Lstat(*socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return errors.New("local hostapd socket unavailable")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return errors.New("local hostapd socket is not root owned")
	}
	link, err := net.InterfaceByName(*iface)
	if err != nil || link.Index <= 0 || len(link.HardwareAddr) != 6 {
		return errors.New("local AP netdev unavailable")
	}
	conn, err := hostapd.Open(*socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	status, err := conn.Request("STATUS", 300*time.Millisecond)
	if err != nil {
		return err
	}
	config, err := conn.Request("GET_CONFIG", 300*time.Millisecond)
	if err != nil {
		return err
	}
	identity, err := hostapd.ParseAPIdentity(status, config, time.Now())
	if err != nil {
		return err
	}
	// A missing PMF field can be completed only by the established exact
	// wmeshd-owned private config/owner-marker check. Platform BSSes never
	// inherit this proof.
	if generated, e := readOwnedAPConfig(*iface, *socket, "/var/run", "/sys/class/net", 0); e == nil {
		if enriched, e := hostapd.EnrichOwnedPMF(identity, status, generated,
			*iface, filepath.Dir(*socket)); e == nil {
			identity = enriched
		}
	}
	var stationMAC [6]byte
	copy(stationMAC[:], mac)
	reply, err := conn.Request("STA "+steering.MACString(stationMAC), 300*time.Millisecond)
	if err != nil {
		return err
	}
	doc, err := validateClientStationReadback(*iface, link.Index, link.HardwareAddr,
		stationMAC, identity, reply, time.Now())
	if err != nil {
		return err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || strings.TrimSpace(string(boot)) == "" {
		return errors.New("client station boot ID unavailable")
	}
	doc.BootID = strings.TrimSpace(string(boot))
	doc.Socket = *socket
	return json.NewEncoder(os.Stdout).Encode(doc)
}

func validateClientStationReadback(iface string, ifindex int, linkMAC net.HardwareAddr,
	station [6]byte, ap hostapd.APIdentity, reply string, now time.Time) (clientStationReadback, error) {
	if iface == "" || ifindex <= 0 || len(linkMAC) != 6 || station == ([6]byte{}) || station[0]&1 != 0 ||
		!ap.Complete() || ap.BSSID[0]&1 != 0 || station == ap.BSSID || ap.PMF > 2 ||
		now.IsZero() || ap.ObservedAt.IsZero() || ap.ObservedAt.After(now) ||
		now.Sub(ap.ObservedAt) > time.Second {
		return clientStationReadback{}, errors.New("client AP or station identity incomplete or stale")
	}
	if !bytes.Equal(linkMAC, ap.BSSID[:]) {
		return clientStationReadback{}, errors.New("hostapd BSSID differs from local AP netdev")
	}
	lines := strings.Split(strings.TrimSpace(reply), "\n")
	if len(lines) < 2 || !strings.EqualFold(strings.TrimSpace(lines[0]), steering.MACString(station)) {
		return clientStationReadback{}, errors.New("exact client station unavailable")
	}
	associated := false
	for _, line := range lines[1:] {
		if flags, ok := strings.CutPrefix(strings.TrimSpace(line), "flags="); ok &&
			strings.Contains(flags, "[AUTH]") && strings.Contains(flags, "[ASSOC]") &&
			strings.Contains(flags, "[AUTHORIZED]") {
			associated = true
		}
	}
	if !associated {
		return clientStationReadback{}, errors.New("client station is not authorized and associated")
	}
	return clientStationReadback{
		Source: "local_hostapd_status_get_config_sta_netdev", Interface: iface,
		Ifindex: ifindex, StationMAC: steering.MACString(station),
		BSSID: steering.MACString(ap.BSSID), SSID: ap.SSID, APAKM: ap.AKM,
		APPMF: ap.PMF, FrequencyMHz: ap.FrequencyMHz, ObservedAt: now, Associated: true,
	}, nil
}
