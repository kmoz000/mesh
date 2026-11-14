//go:build linux

package ptmp

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nlwifi"
)

var ErrNoReadback = errors.New("ptmp: driver did not return the applied airtime weight")

func parseMAC(s string) ([6]byte, bool) {
	var out [6]byte
	m, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(m) != 6 {
		return out, false
	}
	copy(out[:], m)
	return out, true
}

// Collect reads every hostapd station and then uses GET_STATION-by-MAC, the
// path known to work when a QCA station dump is empty.
func Collect(root string, names []string) ([]Sample, []Interface, error) {
	ifaces, err := Discover(root, names)
	if err != nil {
		return nil, nil, err
	}
	samples := make([]Sample, 0, 32)
	for _, iface := range ifaces {
		ifindex, err := nlwifi.IfIndex(iface.Name)
		if err != nil {
			return samples, ifaces, fmt.Errorf("ptmp: %s ifindex: %w", iface.Name, err)
		}
		conn, err := hostapd.Open(iface.Socket)
		if err != nil {
			return samples, ifaces, fmt.Errorf("ptmp: %s control: %w", iface.Name, err)
		}
		macs, listErr := conn.Stations(750 * time.Millisecond)
		conn.Close()
		if listErr != nil {
			return samples, ifaces, fmt.Errorf("ptmp: %s stations: %w", iface.Name, listErr)
		}
		for _, textMAC := range macs {
			if len(samples) >= MaxStations {
				return samples, ifaces, nil
			}
			mac, ok := parseMAC(textMAC)
			if !ok {
				continue
			}
			st, ok, getErr := nlwifi.GetStation(ifindex, mac)
			if getErr != nil {
				return samples, ifaces, fmt.Errorf("ptmp: %s station %s: %w", iface.Name, textMAC, getErr)
			}
			if !ok {
				continue
			}
			samples = append(samples, Sample{
				Interface: iface.Name, IfIndex: ifindex, MAC: mac,
				SignalDBm: st.SignalDBm, InactiveMs: st.InactiveMs,
				RXRate100Kbps: st.RxBitrate100kbps, TXRate100Kbps: st.TxBitrate100kbps,
				RXBytes: st.RxBytes, TXBytes: st.TxBytes, TXPackets: st.TxPackets,
				TXRetries: st.TxRetries, TXFailed: st.TxFailed,
				RXDurationUS: st.RxDurationUS, TXDurationUS: st.TxDurationUS,
				CurrentWeight: st.AirtimeWeight,
				HaveBytes:     st.HaveRxBytes && st.HaveTxBytes,
				HaveTXPackets: st.HaveTxPackets, HaveRetries: st.HaveTxRetries,
				HaveFailed:   st.HaveTxFailed,
				HaveDuration: st.HaveRxDuration && st.HaveTxDuration,
				HaveWeight:   st.HaveAirtimeWeight,
			})
		}
	}
	return samples, ifaces, nil
}

type applied struct {
	ifindex int
	mac     [6]byte
	old     uint16
}

// Apply transactionally writes and reads back a plan. Any unsupported or
// unverifiable station causes all earlier writes in the epoch to roll back.
func Apply(plan []Allocation) (int, error) {
	done := make([]applied, 0, len(plan))
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = nlwifi.SetStationAirtimeWeight(done[i].ifindex, done[i].mac, done[i].old)
		}
	}
	for _, a := range plan {
		if a.IfIndex <= 0 || a.Weight == 0 {
			rollback()
			return 0, errors.New("ptmp: invalid allocation")
		}
		if a.HaveOldWeight && a.OldWeight == a.Weight {
			continue // already verified by the collection readback
		}
		if err := nlwifi.SetStationAirtimeWeight(a.IfIndex, a.MAC, a.Weight); err != nil {
			rollback()
			return 0, fmt.Errorf("ptmp: set %s/%s weight %d: %w", a.Interface, FormatMAC(a.MAC), a.Weight, err)
		}
		done = append(done, applied{ifindex: a.IfIndex, mac: a.MAC, old: a.OldWeight})
		readback, ok, err := nlwifi.GetStation(a.IfIndex, a.MAC)
		if err != nil || !ok || !readback.HaveAirtimeWeight || readback.AirtimeWeight != a.Weight {
			rollback()
			if err != nil {
				return 0, fmt.Errorf("ptmp: read back %s/%s: %w", a.Interface, FormatMAC(a.MAC), err)
			}
			return 0, fmt.Errorf("%w for %s/%s (wanted %d, got %d, present=%v)",
				ErrNoReadback, a.Interface, FormatMAC(a.MAC), a.Weight, readback.AirtimeWeight, readback.HaveAirtimeWeight)
		}
	}
	return len(done), nil
}

// Reset restores the kernel's conventional neutral station weight.
func Reset(root string, names []string, weight uint16) error {
	if weight == 0 {
		weight = 256
	}
	samples, _, err := Collect(root, names)
	if err != nil {
		return err
	}
	for _, s := range samples {
		if err := nlwifi.SetStationAirtimeWeight(s.IfIndex, s.MAC, weight); err != nil {
			return fmt.Errorf("ptmp: reset %s/%s: %w", s.Interface, FormatMAC(s.MAC), err)
		}
	}
	return nil
}

// Restore reapplies captured pre-activation weights for stations still present.
// Stations with no captured weight are left untouched.
func Restore(root string, names []string, baseline map[string]uint16) error {
	samples, _, err := Collect(root, names)
	if err != nil {
		return err
	}
	for _, s := range samples {
		weight, ok := baseline[s.Interface+"/"+FormatMAC(s.MAC)]
		if !ok || weight == 0 || (s.HaveWeight && weight == s.CurrentWeight) {
			continue
		}
		if err := nlwifi.SetStationAirtimeWeight(s.IfIndex, s.MAC, weight); err != nil {
			return fmt.Errorf("ptmp: restore %s/%s: %w", s.Interface, FormatMAC(s.MAC), err)
		}
	}
	return nil
}

func FormatMAC(mac [6]byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}
