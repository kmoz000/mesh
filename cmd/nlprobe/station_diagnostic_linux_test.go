//go:build linux

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"wantasticmesh/internal/nlwifi"
)

func TestStationDiagnosticKeepsMissingDurationsExplicit(t *testing.T) {
	s := nlwifi.Station{MAC: [6]byte{2, 3, 127, 18, 221, 223}, SignalDBm: -42,
		HaveSignal: true, HaveTx: true, TxBitrate100kbps: 19872,
		TxDurationUS: 0, RxDurationUS: 0}
	d := stationDiagnostic("wmbhsta0", 9, s, nlwifi.Survey{}, false)
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, field := range []string{`"tx_duration_available":false`, `"rx_duration_available":false`,
		`"survey_available":false`, `"signal_dbm":-42`, `"tx_rate_100kbps":19872`} {
		if !strings.Contains(got, field) {
			t.Fatalf("missing field %s: %s", field, got)
		}
	}
	for _, absent := range []string{`"tx_duration_us"`, `"rx_duration_us"`, `"survey_active_ms"`} {
		if strings.Contains(got, absent) {
			t.Fatalf("invented missing value %s: %s", absent, got)
		}
	}
	s.HaveTxDuration, s.HaveRxDuration = true, true
	d = stationDiagnostic("wmbhsta0", 9, s, nlwifi.Survey{FreqMHz: 6595, NoiseDBm: -90,
		ActiveMs: 10, BusyMs: 0, HaveFreq: true, HaveNoise: true, HaveTime: true, HaveBusy: true}, true)
	if d.TXDurationUS == nil || *d.TXDurationUS != 0 || d.RXDurationUS == nil ||
		*d.RXDurationUS != 0 || !d.SurveyAvailable {
		t.Fatalf("reported zero counters were treated as missing: %+v", d)
	}
}
