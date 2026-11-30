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
				AssocBootNS: st.AssocBootNS, ConnectedSeconds: st.ConnectedSeconds,
				RXBytesBits: st.RxBytesBits, TXBytesBits: st.TxBytesBits,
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

type weightOps struct {
	get func(int, [6]byte) (nlwifi.Station, bool, error)
	set func(int, [6]byte, uint16) error
}

func (ops weightOps) read(a Allocation) (uint16, error) {
	s, ok, err := ops.get(a.IfIndex, a.MAC)
	if err != nil {
		return 0, err
	}
	if !ok || !s.HaveAirtimeWeight || s.AirtimeWeight == 0 {
		return 0, ErrNoReadback
	}
	return s.AirtimeWeight, nil
}

// Restore only a value this writer installed. A different current value
// belongs to another writer and must not be overwritten.
func (ops weightOps) restore(a Allocation) error {
	current, err := ops.read(a)
	if err != nil {
		return err
	}
	if current != a.Weight {
		return nil
	}
	setErr := ops.set(a.IfIndex, a.MAC, a.OldWeight)
	restored, err := ops.read(a)
	if err == nil && restored == a.OldWeight {
		return nil
	}
	return errors.Join(ErrNoReadback, setErr, err)
}

// ApplyTracked returns only owned changes. If a transaction fails, it returns
// attempts that could not be proven restored, for a guarded shutdown retry.
func ApplyTracked(plan []Allocation) ([]Allocation, error) {
	return (weightOps{nlwifi.GetStation, nlwifi.SetStationAirtimeWeight}).apply(plan)
}

func (ops weightOps) apply(plan []Allocation) ([]Allocation, error) {
	for _, a := range plan {
		if a.IfIndex <= 0 || a.Weight == 0 {
			return nil, errors.New("ptmp: invalid allocation")
		}
		if !a.HaveOldWeight || a.OldWeight == 0 {
			return nil, fmt.Errorf("%w: %s/%s has no prior weight", ErrNoReadback, a.Interface, FormatMAC(a.MAC))
		}
	}
	var changed []Allocation
	var failure error
	for _, a := range plan {
		current, err := ops.read(a)
		if err != nil || current != a.OldWeight {
			failure = fmt.Errorf("ptmp: stale or missing %s/%s weight: %w", a.Interface, FormatMAC(a.MAC), errors.Join(ErrNoReadback, err))
			break
		}
		if current == a.Weight {
			continue
		}
		changed = append(changed, a)
		// A driver may change state before returning an error. Include this
		// attempt in rollback, which independently inspects the live value.
		if err = ops.set(a.IfIndex, a.MAC, a.Weight); err != nil {
			failure = fmt.Errorf("ptmp: set %s/%s: %w", a.Interface, FormatMAC(a.MAC), err)
			break
		}
		current, err = ops.read(a)
		if err != nil || current != a.Weight {
			failure = fmt.Errorf("ptmp: verify %s/%s: %w", a.Interface, FormatMAC(a.MAC), errors.Join(ErrNoReadback, err))
			break
		}
	}
	if failure == nil {
		return changed, nil
	}
	var pending []Allocation
	for i := len(changed) - 1; i >= 0; i-- {
		if err := ops.restore(changed[i]); err != nil {
			pending = append(pending, changed[i])
			failure = errors.Join(failure, fmt.Errorf("ptmp: rollback %s/%s: %w", changed[i].Interface, FormatMAC(changed[i].MAC), err))
		}
	}
	return pending, failure
}

func Apply(plan []Allocation) (int, error) {
	changed, err := ApplyTracked(plan)
	if err != nil {
		return 0, err
	}
	return len(changed), nil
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

// RestoreOwned independently restores each still-matching station using its
// original baseline. Interface recreation, station loss and outside writes
// cannot redirect the restore to a different station weight.
func RestoreOwned(changes []Allocation) error {
	ops := weightOps{nlwifi.GetStation, nlwifi.SetStationAirtimeWeight}
	var result error
	for _, a := range changes {
		index, err := nlwifi.IfIndex(a.Interface)
		if err != nil || index != a.IfIndex {
			continue
		}
		if err := ops.restore(a); err != nil {
			result = errors.Join(result, fmt.Errorf("ptmp: restore %s/%s: %w", a.Interface, FormatMAC(a.MAC), err))
		}
	}
	return result
}

func FormatMAC(mac [6]byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}
