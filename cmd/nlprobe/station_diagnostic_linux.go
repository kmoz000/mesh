//go:build linux

package main

import (
	"fmt"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
)

// stationReport preserves availability separately from value. In particular,
// a missing duration is never replaced by a PHY-rate or byte-count estimate.
type stationReport struct {
	TXPHY               nl80211.RateDetails `json:"tx_phy,omitzero"`
	RXPHY               nl80211.RateDetails `json:"rx_phy,omitzero"`
	Interface           string              `json:"interface"`
	Ifindex             int                 `json:"ifindex"`
	PeerMAC             string              `json:"peer_mac"`
	SignalAvailable     bool                `json:"signal_available"`
	SignalDBm           *int8               `json:"signal_dbm,omitempty"`
	TXRateAvailable     bool                `json:"tx_rate_available"`
	TXRate100Kbps       *uint32             `json:"tx_rate_100kbps,omitempty"`
	RXRateAvailable     bool                `json:"rx_rate_available"`
	RXRate100Kbps       *uint32             `json:"rx_rate_100kbps,omitempty"`
	TXDurationAvailable bool                `json:"tx_duration_available"`
	TXDurationUS        *uint64             `json:"tx_duration_us,omitempty"`
	RXDurationAvailable bool                `json:"rx_duration_available"`
	RXDurationUS        *uint64             `json:"rx_duration_us,omitempty"`
	SurveyAvailable     bool                `json:"survey_available"`
	SurveyFrequencyMHz  *uint32             `json:"survey_frequency_mhz,omitempty"`
	SurveyNoiseDBm      *int8               `json:"survey_noise_dbm,omitempty"`
	SurveyActiveMS      *uint64             `json:"survey_active_ms,omitempty"`
	SurveyBusyMS        *uint64             `json:"survey_busy_ms,omitempty"`
}

func stationDiagnostic(iface string, ifindex int, station nlwifi.Station,
	survey nlwifi.Survey, surveyFound bool) stationReport {
	d := stationReport{
		TXPHY: station.TXPHY, RXPHY: station.RXPHY,
		Interface: iface, Ifindex: ifindex,
		PeerMAC: fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
			station.MAC[0], station.MAC[1], station.MAC[2], station.MAC[3], station.MAC[4], station.MAC[5]),
		SignalAvailable:     station.HaveSignal,
		TXRateAvailable:     station.HaveTx,
		RXRateAvailable:     station.HaveRx,
		TXDurationAvailable: station.HaveTxDuration,
		RXDurationAvailable: station.HaveRxDuration,
		SurveyAvailable:     surveyFound && survey.CompleteForModel(),
	}
	if station.HaveSignal {
		d.SignalDBm = &station.SignalDBm
	}
	if station.HaveTx {
		d.TXRate100Kbps = &station.TxBitrate100kbps
	}
	if station.HaveRx {
		d.RXRate100Kbps = &station.RxBitrate100kbps
	}
	if station.HaveTxDuration {
		d.TXDurationUS = &station.TxDurationUS
	}
	if station.HaveRxDuration {
		d.RXDurationUS = &station.RxDurationUS
	}
	if d.SurveyAvailable {
		d.SurveyFrequencyMHz = &survey.FreqMHz
		d.SurveyNoiseDBm = &survey.NoiseDBm
		d.SurveyActiveMS = &survey.ActiveMs
		d.SurveyBusyMS = &survey.BusyMs
	}
	return d
}
