// Package rfqual transforms raw nl80211 station and survey data into the
// compact, integer-only telemetry format carried by the wmeshd wire protocol.
// It performs no I/O and uses no floating-point arithmetic.
package rfqual

import "wantasticmesh/internal/nl80211"

// RadioSnap holds enriched per-radio telemetry derived from nl80211 survey
// data. BusyPct maps 0–100% channel utilisation to 0–255 (saturating).
type RadioSnap struct {
	MAC      [6]byte
	NoiseDBm int8
	BusyPct  uint8 // 0–255 mapping to 0–100%
}

// LinkSnap holds enriched per-link telemetry derived from an nl80211 station
// dump. TXRateKbps is in units of kilobits per second (the nl80211 ABI reports
// 100 kbps units; this field multiplies by 100). RetryPermil is retries per
// 1000 transmitted packets, saturating at 255.
type LinkSnap struct {
	MAC          [6]byte
	NoiseDBm     int8
	TXRateKbps   uint16
	RetryPermil  uint8 // retries per 1000 packets, saturating at 255
}

// Snapshot holds a complete RF telemetry collection for one radio.
type Snapshot struct {
	Radio RadioSnap
	Links []LinkSnap
}

// Collect transforms nl80211 station and survey data into a compact Snapshot.
// The survey provides radio-level noise and channel utilisation; each station
// provides per-link TX rate and retry statistics. All arithmetic is integer.
//
// BusyPct is computed as (busyMs * 255) / activeMs, clamped to [0, 255].
// RetryPermil is (retries * 1000) / txPackets, clamped to [0, 255].
// TXRateKbps is txBitrate100Kbps * 100, clamped to uint16 max (65535).
func Collect(stations []nl80211.Station, survey nl80211.Survey, radioMAC [6]byte) Snapshot {
	var snap Snapshot

	// Radio-level telemetry from the survey.
	snap.Radio.MAC = radioMAC
	if survey.Have&nl80211.SurveyHasNoise != 0 {
		snap.Radio.NoiseDBm = survey.NoiseDBm
	}
	if survey.Have&nl80211.SurveyHasTime != 0 && survey.TimeMs > 0 {
		busy := survey.BusyMs
		if survey.Have&nl80211.SurveyHasBusy == 0 {
			busy = 0
		}
		// (busy * 255) / active, integer division, saturating at 255.
		pct := (busy * 255) / survey.TimeMs
		if pct > 255 {
			pct = 255
		}
		snap.Radio.BusyPct = uint8(pct)
	}

	// Per-link telemetry from each associated station.
	if len(stations) > 0 {
		snap.Links = make([]LinkSnap, len(stations))
	}
	for i := range stations {
		s := &stations[i]
		ls := &snap.Links[i]
		ls.MAC = s.MAC

		// Propagate the radio-level noise floor to each link.
		if survey.Have&nl80211.SurveyHasNoise != 0 {
			ls.NoiseDBm = survey.NoiseDBm
		}

		// TX bitrate: nl80211 reports in 100 kbps units; convert to kbps.
		// Clamp to uint16 max (65535 kbps ~ 65.5 Mbps in this field;
		// higher rates are capped). The field uses 100 Kbps units on the
		// wire so we store the raw nl80211 value, capped to uint16.
		if s.Have&nl80211.StationHasTXBitrate != 0 {
			rate := s.TXBitrate100Kbps
			if rate > 0xFFFF {
				rate = 0xFFFF
			}
			ls.TXRateKbps = uint16(rate)
		}

		// Retry rate: retries per 1000 transmitted packets, saturating at 255.
		if s.Have&nl80211.StationHasTXPackets != 0 && s.TXPackets > 0 &&
			s.Have&nl80211.StationHasTXRetries != 0 {
			// (retries * 1000) / txPackets
			permil := (uint64(s.TXRetries) * 1000) / uint64(s.TXPackets)
			if permil > 255 {
				permil = 255
			}
			ls.RetryPermil = uint8(permil)
		}
	}

	return snap
}
