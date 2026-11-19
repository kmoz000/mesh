package rfqual

import (
	"testing"

	"wantasticmesh/internal/nl80211"
)

func BenchmarkCollect1Station(b *testing.B) {
	stations := []nl80211.Station{{
		MAC:               [6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF},
		SignalDBm:         -52,
		TXBitrate100Kbps:  12006,
		TXRetries:         150,
		TXPackets:         10000,
		TXFailed:          5,
		Have:              nl80211.StationHasTXBitrate | nl80211.StationHasTXPackets | nl80211.StationHasTXRetries,
	}}
	survey := nl80211.Survey{
		NoiseDBm: -92,
		TimeMs:   1000,
		BusyMs:   120,
		Have:     nl80211.SurveyHasNoise | nl80211.SurveyHasTime | nl80211.SurveyHasBusy,
	}
	mac := [6]byte{0x02, 0x03, 0x7F, 0x12, 0xCD, 0xCE}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Collect(stations, survey, mac)
	}
}

func BenchmarkCollect8Stations(b *testing.B) {
	stations := make([]nl80211.Station, 8)
	for i := range stations {
		stations[i] = nl80211.Station{
			MAC:               [6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, byte(i)},
			SignalDBm:         -52 - int8(i*3),
			TXBitrate100Kbps:  12006 - uint32(i*500),
			TXRetries:         uint32(100 + i*20),
			TXPackets:         10000,
			TXFailed:          uint32(i),
			Have:              nl80211.StationHasTXBitrate | nl80211.StationHasTXPackets | nl80211.StationHasTXRetries,
		}
	}
	survey := nl80211.Survey{
		NoiseDBm: -92,
		TimeMs:   1000,
		BusyMs:   120,
		Have:     nl80211.SurveyHasNoise | nl80211.SurveyHasTime | nl80211.SurveyHasBusy,
	}
	mac := [6]byte{0x02, 0x03, 0x7F, 0x12, 0xCD, 0xCE}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Collect(stations, survey, mac)
	}
}

func BenchmarkScore(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = Score(38, 12006, 30, 15)
	}
}

func BenchmarkShouldSwitch(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = ShouldSwitch(4200, 4800, 300)
	}
}
