//go:build linux

package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/nlwifi"
)

func TestStationReportTracksRecentRetries(t *testing.T) {
	m := measuredNeighbors{}
	s := nlwifi.Station{MAC: [6]byte{2, 3}, HaveSignal: true, SignalDBm: -56, HaveTx: true, TxBitrate100kbps: 51000, HaveTxPackets: true, HaveTxRetries: true, TxPackets: 10000, TxRetries: 9000}
	sv := nlwifi.Survey{HaveNoise: true, NoiseDBm: -93}
	start := time.Unix(100, 0)
	sample := func(idx int, since time.Duration) uint8 {
		t.Helper()
		r := m.stationRecord(idx, 4, s, &sv, 1, start.Add(since))
		if r.RSSI != -56 || r.TXRate != 51000 || r.NoiseDBm != -93 || r.LocalRadio != 4 || r.Peer != s.MAC {
			t.Fatalf("incomplete wire record %+v", r)
		}
		return r.RetryPermil
	}
	if got := sample(7, 0); got != 0 {
		t.Fatal("historical counters used", got)
	}
	s.TxPackets += 20
	s.TxRetries += 4
	if got := sample(7, time.Second); got != 200 {
		t.Fatal("interval retry rate", got)
	}
	if got := sample(7, 1100*time.Millisecond); got != 200 {
		t.Fatal("status/report sample mismatch", got)
	}
	if got := sample(8, 1200*time.Millisecond); got != 0 {
		t.Fatal("new interface reused counters", got)
	}
	s.TxPackets++
	s.TxRetries++
	if got := sample(7, 2*time.Second); got != 0 {
		t.Fatal("low traffic triggered retry signal", got)
	}
	s.TxPackets += 10
	s.TxRetries += 20
	if got := sample(7, 3*time.Second); got != 255 {
		t.Fatal("saturation", got)
	}
	s.TxRetries = 1
	if got := sample(7, 3100*time.Millisecond); got != 0 {
		t.Fatal("counter reset", got)
	}
	s.TxPackets += 100
	s.TxRetries += 100
	if got := sample(7, 7*time.Second); got != 0 {
		t.Fatal("stale interval", got)
	}
	s.HaveTxRetries = false
	if got := sample(7, 8*time.Second); got != 0 {
		t.Fatal("missing counters", got)
	}
	s.HaveTxRetries = true
	if got := sample(7, 9*time.Second); got != 0 {
		t.Fatal("resumed counters", got)
	}
	r := m.stationRecord(7, 4, nlwifi.Station{}, nil, 0, start)
	if r.NoiseDBm != 0 || r.TXRate != 0 || r.RSSI != 0 || r.RetryPermil != 0 {
		t.Fatal(r)
	}
}
