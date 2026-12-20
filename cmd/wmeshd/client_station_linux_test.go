//go:build linux

package main

import (
	"net"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

func TestValidateClientStationReadbackRequiresExactCurrentAPAndAuthorizedSTA(t *testing.T) {
	now := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	ap := hostapd.APIdentity{BSSID: [6]byte{2, 3, 4, 5, 6, 7}, SSID: "client-mesh",
		AKM: "SAE", PMF: 2, PMFKnown: true, FrequencyMHz: 5955, ObservedAt: now.Add(-time.Millisecond)}
	sta := [6]byte{2, 8, 9, 10, 11, 12}
	link := net.HardwareAddr(ap.BSSID[:])
	reply := "02:08:09:0a:0b:0c\nflags=[AUTH][ASSOC][AUTHORIZED]\n"
	got, err := validateClientStationReadback("ath3", 42, link, sta, ap, reply, now)
	if err != nil || !got.Associated || got.StationMAC != "02:08:09:0a:0b:0c" ||
		got.BSSID != "02:03:04:05:06:07" || got.APAKM != "SAE" || got.APPMF != 2 {
		t.Fatalf("valid readback=%+v err=%v", got, err)
	}
	for name, mutate := range map[string]func(*hostapd.APIdentity, *net.HardwareAddr, *string){
		"missing PMF": func(a *hostapd.APIdentity, _ *net.HardwareAddr, _ *string) { a.PMFKnown = false },
		"stale AP":    func(a *hostapd.APIdentity, _ *net.HardwareAddr, _ *string) { a.ObservedAt = now.Add(-2 * time.Second) },
		"netdev BSSID mismatch": func(_ *hostapd.APIdentity, mac *net.HardwareAddr, _ *string) {
			*mac = net.HardwareAddr{2, 3, 4, 5, 6, 8}
		},
		"other station": func(_ *hostapd.APIdentity, _ *net.HardwareAddr, r *string) {
			*r = strings.Replace(*r, "02:08:09:0a:0b:0c", "02:08:09:0a:0b:0d", 1)
		},
		"not authorized": func(_ *hostapd.APIdentity, _ *net.HardwareAddr, r *string) {
			*r = strings.Replace(*r, "[AUTHORIZED]", "", 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := ap
			m := append(net.HardwareAddr(nil), link...)
			r := reply
			mutate(&a, &m, &r)
			if _, err := validateClientStationReadback("ath3", 42, m, sta, a, r, now); err == nil {
				t.Fatal("unqualified local association accepted")
			}
		})
	}
}
