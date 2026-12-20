//go:build linux

package backhaul

import (
	"fmt"

	"wantasticmesh/internal/nl80211"
)

// CheckAPChannel reads current AP vdevs before forming a station on a radio
// that also carries an AP. A single-channel driver cannot keep an AP on one
// frequency while its station scans or joins another. Unknown AP frequency
// fails closed; a radio with no AP does not need a pinned station frequency.
func CheckAPChannel(phy, stationFreqMHz int) error {
	if phy < 0 || stationFreqMHz < 0 {
		return fmt.Errorf("backhaul: invalid fallback phy or frequency")
	}
	interfaces, err := nl80211.Interfaces()
	if err != nil {
		return fmt.Errorf("backhaul: inspect radio phy%d: %w", phy, err)
	}
	return checkAPChannel(phy, stationFreqMHz, interfaces)
}

// CompatibleParentCandidates filters before ranking so a stronger AP on an
// incompatible channel cannot hide a usable alternate on a shared PHY.
func CompatibleParentCandidates(phy int, candidates []Candidate) ([]Candidate, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	interfaces, err := nl80211.Interfaces()
	if err != nil {
		return nil, err
	}
	eligible := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if checkAPChannel(phy, c.FrequencyMHz, interfaces) == nil {
			eligible = append(eligible, c)
		}
	}
	return eligible, nil
}

func checkAPChannel(phy, stationFreqMHz int, interfaces []nl80211.Interface) error {
	for _, iface := range interfaces {
		if iface.Wiphy != phy || iface.Type != nl80211.InterfaceTypeAP {
			continue
		}
		if !iface.HaveFreq || iface.FreqMHz == 0 {
			return fmt.Errorf("backhaul: AP %s on phy%d has no reported channel; fallback station not formed", iface.Name, phy)
		}
		if stationFreqMHz == 0 {
			return fmt.Errorf("backhaul: AP %s on phy%d uses %d MHz; pin backhaul_freq before forming a concurrent station", iface.Name, phy, iface.FreqMHz)
		}
		if int(iface.FreqMHz) != stationFreqMHz {
			return fmt.Errorf("backhaul: AP %s on phy%d uses %d MHz, fallback station pinned to %d MHz", iface.Name, phy, iface.FreqMHz, stationFreqMHz)
		}
	}
	return nil
}
