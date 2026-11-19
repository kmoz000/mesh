package rfqual

import (
	"testing"

	"wantasticmesh/internal/nl80211"
)

func TestCollectRadioNoise(t *testing.T) {
	survey := nl80211.Survey{
		NoiseDBm: -92,
		Have:     nl80211.SurveyHasNoise | nl80211.SurveyHasTime | nl80211.SurveyHasBusy,
		TimeMs:   1000,
		BusyMs:   0,
	}
	snap := Collect(nil, survey, [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff})
	if snap.Radio.NoiseDBm != -92 {
		t.Fatalf("noise = %d, want -92", snap.Radio.NoiseDBm)
	}
	if snap.Radio.MAC != [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff} {
		t.Fatalf("MAC mismatch")
	}
}

func TestCollectBusyPct(t *testing.T) {
	cases := []struct {
		name    string
		busy    uint64
		active  uint64
		have    uint8
		want    uint8
	}{
		{"zero", 0, 1000, nl80211.SurveyHasTime | nl80211.SurveyHasBusy, 0},
		{"half", 500, 1000, nl80211.SurveyHasTime | nl80211.SurveyHasBusy, 127},
		{"full", 1000, 1000, nl80211.SurveyHasTime | nl80211.SurveyHasBusy, 255},
		{"over", 1500, 1000, nl80211.SurveyHasTime | nl80211.SurveyHasBusy, 255}, // saturating
		{"no-active", 500, 0, nl80211.SurveyHasTime | nl80211.SurveyHasBusy, 0},  // div by zero guard
		{"no-time-flag", 500, 1000, nl80211.SurveyHasBusy, 0},                     // missing SurveyHasTime
		{"no-busy-flag", 0, 1000, nl80211.SurveyHasTime, 0},                       // missing SurveyHasBusy
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			survey := nl80211.Survey{
				Have:   tc.have,
				TimeMs: tc.active,
				BusyMs: tc.busy,
			}
			snap := Collect(nil, survey, [6]byte{})
			if snap.Radio.BusyPct != tc.want {
				t.Fatalf("BusyPct = %d, want %d", snap.Radio.BusyPct, tc.want)
			}
		})
	}
}

func TestCollectLinkTXRate(t *testing.T) {
	stations := []nl80211.Station{
		{
			MAC:              [6]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
			Have:             nl80211.StationHasTXBitrate,
			TXBitrate100Kbps: 2402, // 240.2 Mbps in 100kbps units
		},
	}
	snap := Collect(stations, nl80211.Survey{}, [6]byte{})
	if len(snap.Links) != 1 {
		t.Fatalf("links = %d, want 1", len(snap.Links))
	}
	if snap.Links[0].TXRateKbps != 2402 {
		t.Fatalf("TXRateKbps = %d, want 2402", snap.Links[0].TXRateKbps)
	}
}

func TestCollectLinkTXRateSaturates(t *testing.T) {
	stations := []nl80211.Station{
		{
			Have:             nl80211.StationHasTXBitrate,
			TXBitrate100Kbps: 100000, // exceeds uint16 max
		},
	}
	snap := Collect(stations, nl80211.Survey{}, [6]byte{})
	if snap.Links[0].TXRateKbps != 0xFFFF {
		t.Fatalf("TXRateKbps = %d, want %d (saturated)", snap.Links[0].TXRateKbps, uint16(0xFFFF))
	}
}

func TestCollectRetryPermil(t *testing.T) {
	cases := []struct {
		name      string
		retries   uint32
		txPackets uint32
		have      uint16
		want      uint8
	}{
		{"zero", 0, 1000, nl80211.StationHasTXRetries | nl80211.StationHasTXPackets, 0},
		{"10-per-1000", 10, 1000, nl80211.StationHasTXRetries | nl80211.StationHasTXPackets, 10},
		{"500-per-1000", 500, 1000, nl80211.StationHasTXRetries | nl80211.StationHasTXPackets, 255}, // saturates at 255
		{"1000-per-1000", 1000, 1000, nl80211.StationHasTXRetries | nl80211.StationHasTXPackets, 255},
		{"no-packets", 10, 0, nl80211.StationHasTXRetries | nl80211.StationHasTXPackets, 0},
		{"missing-retry-flag", 10, 1000, nl80211.StationHasTXPackets, 0},
		{"missing-packet-flag", 10, 1000, nl80211.StationHasTXRetries, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stations := []nl80211.Station{
				{
					Have:      tc.have,
					TXRetries: tc.retries,
					TXPackets: tc.txPackets,
				},
			}
			snap := Collect(stations, nl80211.Survey{}, [6]byte{})
			if snap.Links[0].RetryPermil != tc.want {
				t.Fatalf("RetryPermil = %d, want %d", snap.Links[0].RetryPermil, tc.want)
			}
		})
	}
}

func TestCollectLinkNoiseFromSurvey(t *testing.T) {
	stations := []nl80211.Station{{MAC: [6]byte{1, 2, 3, 4, 5, 6}}}
	survey := nl80211.Survey{NoiseDBm: -95, Have: nl80211.SurveyHasNoise}
	snap := Collect(stations, survey, [6]byte{})
	if snap.Links[0].NoiseDBm != -95 {
		t.Fatalf("link noise = %d, want -95", snap.Links[0].NoiseDBm)
	}
}

func TestCollectNoStations(t *testing.T) {
	snap := Collect(nil, nl80211.Survey{}, [6]byte{})
	if snap.Links != nil {
		t.Fatalf("expected nil links, got %d", len(snap.Links))
	}
}

func TestCollectLinkMAC(t *testing.T) {
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	stations := []nl80211.Station{{MAC: mac}}
	snap := Collect(stations, nl80211.Survey{}, [6]byte{})
	if snap.Links[0].MAC != mac {
		t.Fatalf("link MAC mismatch")
	}
}

func TestCollectNoSurveyNoise(t *testing.T) {
	stations := []nl80211.Station{{MAC: [6]byte{1}}}
	snap := Collect(stations, nl80211.Survey{}, [6]byte{})
	if snap.Radio.NoiseDBm != 0 {
		t.Fatalf("noise should be 0 when no flag, got %d", snap.Radio.NoiseDBm)
	}
	if snap.Links[0].NoiseDBm != 0 {
		t.Fatalf("link noise should be 0 when no flag, got %d", snap.Links[0].NoiseDBm)
	}
}
