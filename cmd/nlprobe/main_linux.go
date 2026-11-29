//go:build linux

// nlprobe is a read-only diagnostic for the nl80211 telemetry binding
// (internal/nlwifi): per-interface channel survey (airtime) and associated
// station metrics (RSSI, PHY bitrate). It changes nothing on the radio.
// Usage: nlprobe <iface> [iface...] | --interfaces | --check-ap-channel PHY FREQ_MHZ
package main

import (
	"fmt"
	"os"
	"strconv"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: nlprobe <iface> [iface...] | --interfaces | --check-ap-channel PHY FREQ_MHZ")
		os.Exit(2)
	}
	if os.Args[1] == "--interfaces" {
		if len(os.Args) != 2 {
			fmt.Fprintln(os.Stderr, "usage: nlprobe --interfaces")
			os.Exit(2)
		}
		interfaces, err := nl80211.Interfaces()
		if err != nil {
			fmt.Fprintln(os.Stderr, "nl80211 interface dump:", err)
			os.Exit(1)
		}
		for _, iface := range interfaces {
			channel := "unknown"
			if iface.HaveFreq {
				channel = fmt.Sprintf("%d", iface.FreqMHz)
			}
			fmt.Printf("ifindex=%d name=%s phy=%d type=%d freq_mhz=%s\n",
				iface.Ifindex, iface.Name, iface.Wiphy, iface.Type, channel)
		}
		return
	}
	if os.Args[1] == "--check-ap-channel" {
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, "usage: nlprobe --check-ap-channel PHY FREQ_MHZ")
			os.Exit(2)
		}
		phy, phyErr := strconv.Atoi(os.Args[2])
		freq, freqErr := strconv.Atoi(os.Args[3])
		if phyErr != nil || freqErr != nil {
			fmt.Fprintln(os.Stderr, "phy and frequency must be integers")
			os.Exit(2)
		}
		if err := backhaul.CheckAPChannel(phy, freq); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("AP-CHANNEL-OK phy=%d station_freq_mhz=%d\n", phy, freq)
		return
	}
	for _, iface := range os.Args[1:] {
		idx, err := nlwifi.IfIndex(iface)
		if err != nil {
			fmt.Printf("=== %s: ifindex error: %v\n", iface, err)
			continue
		}
		fmt.Printf("=== %s (ifindex %d) ===\n", iface, idx)
		if sv, ok, err := nlwifi.SurveyInUse(idx); err != nil {
			fmt.Printf("  survey: error: %v\n", err)
		} else if ok {
			fmt.Printf("  survey: freq=%dMHz noise=%ddBm util=%.1f%% (busy=%d active=%d ms)\n",
				sv.FreqMHz, sv.NoiseDBm, sv.Utilization()*100, sv.BusyMs, sv.ActiveMs)
		} else {
			fmt.Println("  survey: no in-use channel reported")
		}
		stas, err := nlwifi.Stations(idx)
		if err != nil {
			fmt.Printf("  stations: error: %v\n", err)
			continue
		}
		fmt.Printf("  stations: %d\n", len(stas))
		for _, s := range stas {
			fmt.Printf("    %02x:%02x:%02x:%02x:%02x:%02x signal=%ddBm rx=%.1f tx=%.1f Mbps inactive=%dms tx_duration_available=%t rx_duration_available=%t",
				s.MAC[0], s.MAC[1], s.MAC[2], s.MAC[3], s.MAC[4], s.MAC[5],
				s.SignalDBm, s.RxMbps(), s.TxMbps(), s.InactiveMs, s.HaveTxDuration, s.HaveRxDuration)
			if s.HaveTxDuration {
				fmt.Printf(" tx_duration_us=%d", s.TxDurationUS)
			}
			if s.HaveRxDuration {
				fmt.Printf(" rx_duration_us=%d", s.RxDurationUS)
			}
			fmt.Println()
		}
	}
	fmt.Println("NLPROBE-OK")
}
