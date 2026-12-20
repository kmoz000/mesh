//go:build linux

// Package nlwifi adapts the generic, dependency-free nl80211 client to the
// small telemetry API used by the mesh control plane.
package nlwifi

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"wantasticmesh/internal/nl80211"
)

type Station struct {
	AssocBootNS       uint64
	ConnectedSeconds  uint32
	RXPHY, TXPHY      nl80211.RateDetails
	MAC               [6]byte
	SignalDBm         int8
	RxBitrate100kbps  uint32
	TxBitrate100kbps  uint32
	InactiveMs        uint32
	RxBytes           uint64
	TxBytes           uint64
	RxBytesBits       uint8 // 32 or 64; zero when absent
	TxBytesBits       uint8
	RxPackets         uint32
	TxPackets         uint32
	TxRetries         uint32
	TxFailed          uint32
	RxDurationUS      uint64
	TxDurationUS      uint64
	AirtimeWeight     uint16
	HaveInactive      bool
	HaveSignal        bool
	HaveRx            bool
	HaveTx            bool
	HaveRxBytes       bool
	HaveTxBytes       bool
	HaveRxPackets     bool
	HaveTxPackets     bool
	HaveTxRetries     bool
	HaveTxFailed      bool
	HaveRxDuration    bool
	HaveTxDuration    bool
	HaveAirtimeWeight bool
}

func (s Station) RxMbps() float64 { return float64(s.RxBitrate100kbps) / 10 }
func (s Station) TxMbps() float64 { return float64(s.TxBitrate100kbps) / 10 }

type Survey struct {
	FreqMHz   uint32
	NoiseDBm  int8
	ActiveMs  uint64
	BusyMs    uint64
	HaveFreq  bool
	HaveNoise bool
	HaveTime  bool
	HaveBusy  bool
}

// CompleteForModel requires the raw driver to report every channel feature.
// A missing busy counter is not an idle channel, and a missing noise value is
// not a 0 dBm observation.
func (s Survey) CompleteForModel() bool {
	return s.HaveFreq && s.HaveNoise && s.HaveTime && s.HaveBusy &&
		s.FreqMHz > 0 && s.NoiseDBm < 0 && s.ActiveMs > 0 && s.BusyMs <= s.ActiveMs
}

func (s Survey) Utilization() float64 {
	if s.ActiveMs == 0 {
		return 0
	}
	u := float64(s.BusyMs) / float64(s.ActiveMs)
	if u > 1 {
		return 1
	}
	return u
}

var ErrNL = errors.New("nlwifi: nl80211 operation failed")

func convert(s nl80211.Station) Station {
	// Enable this measured T2 firmware quirk explicitly. A generic positive
	// signal may be a quality scale; do not silently relabel it as dBm.
	signal := s.SignalDBm
	if s.Have&nl80211.StationHasSignal != 0 && signal > 0 {
		if os.Getenv("WMESH_QCA_RSSI_MAGNITUDE") == "1" {
			signal = -signal
		} else {
			signal = 0
			s.Have &^= nl80211.StationHasSignal
		}
	}
	return Station{
		RXPHY: s.RXPHY, TXPHY: s.TXPHY,
		MAC: s.MAC, SignalDBm: signal, RxBitrate100kbps: s.RXBitrate100Kbps,
		TxBitrate100kbps: s.TXBitrate100Kbps, InactiveMs: s.InactiveMs,
		AssocBootNS: s.AssocBootNS, ConnectedSeconds: s.ConnectedSeconds,
		HaveInactive: s.Have&nl80211.StationHasInactive != 0,
		HaveSignal:   s.Have&nl80211.StationHasSignal != 0,
		HaveRx:       s.Have&nl80211.StationHasRXBitrate != 0,
		HaveTx:       s.Have&nl80211.StationHasTXBitrate != 0,
		RxBytes:      s.RXBytes, TxBytes: s.TXBytes,
		RxBytesBits: s.RXBytesBits, TxBytesBits: s.TXBytesBits,
		RxPackets: s.RXPackets,
		TxPackets: s.TXPackets, TxRetries: s.TXRetries, TxFailed: s.TXFailed,
		RxDurationUS: s.RXDurationUS, TxDurationUS: s.TXDurationUS,
		AirtimeWeight:     s.AirtimeWeight,
		HaveRxBytes:       s.Have&nl80211.StationHasRXBytes != 0,
		HaveTxBytes:       s.Have&nl80211.StationHasTXBytes != 0,
		HaveRxPackets:     s.Have&nl80211.StationHasRXPackets != 0,
		HaveTxPackets:     s.Have&nl80211.StationHasTXPackets != 0,
		HaveTxRetries:     s.Have&nl80211.StationHasTXRetries != 0,
		HaveTxFailed:      s.Have&nl80211.StationHasTXFailed != 0,
		HaveRxDuration:    s.Have&nl80211.StationHasRXDuration != 0,
		HaveTxDuration:    s.Have&nl80211.StationHasTXDuration != 0,
		HaveAirtimeWeight: s.Have&nl80211.StationHasAirtimeWeight != 0,
	}
}

func Stations(ifindex int) ([]Station, error) {
	got, err := nl80211.Stations(ifindex)
	if err != nil {
		return nil, err
	}
	out := make([]Station, len(got))
	for i := range got {
		out[i] = convert(got[i])
	}
	return out, nil
}

func GetStation(ifindex int, mac [6]byte) (Station, bool, error) {
	s, ok, err := nl80211.GetStation(ifindex, mac)
	if err != nil || !ok {
		return Station{}, ok, err
	}
	return convert(s), true, nil
}

func SurveyInUse(ifindex int) (Survey, bool, error) {
	s, ok, err := nl80211.SurveyInUse(ifindex)
	if err != nil || !ok {
		return Survey{}, ok, err
	}
	return Survey{
		FreqMHz: s.FrequencyMHz, NoiseDBm: s.NoiseDBm, ActiveMs: s.TimeMs, BusyMs: s.BusyMs,
		HaveFreq:  s.Have&nl80211.SurveyHasFrequency != 0,
		HaveNoise: s.Have&nl80211.SurveyHasNoise != 0,
		HaveTime:  s.Have&nl80211.SurveyHasTime != 0,
		HaveBusy:  s.Have&nl80211.SurveyHasBusy != 0,
	}, true, nil
}

func SetStationAirtimeWeight(ifindex int, mac [6]byte, weight uint16) error {
	return nl80211.SetStationAirtimeWeight(ifindex, mac, weight)
}

func IfIndex(iface string) (int, error) {
	if iface == "" {
		return 0, errors.New("nlwifi: empty interface name")
	}
	b, err := os.ReadFile("/sys/class/net/" + iface + "/ifindex")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}
