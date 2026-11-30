package main

import (
	"bytes"
	"encoding/json"
	"os"

	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/qsdk/peerstats"
)

func TestPeerRateT2Conflict(t *testing.T) {
	// The real capnmgdhppg1 nl80211 values are archived in relay-monitor.txt
	// (f560ce3). The same peer's QSDK data fields are in the MTU root
	// archive, B.relay-after (cbeff19). Use controlled read times here.
	now := time.Unix(1000, 0).UTC()
	age := uint32(0)
	v := uint32(42704)
	r := peerRateReport{InactiveMs: &age, Interface: "capnmgdhppg1", Peer: "0e:03:7f:12:41:41", LastRead: now.Add(-time.Millisecond), TX: &v, RX: &v, NativeRead: now}
	r.Native = &peerstats.Rates{Interface: r.Interface, Peer: r.Peer, LastTXKbps: 2402000, LastRXKbps: 2402000, SampledAt: now}
	r.compare(now, false)
	for _, c := range []rateComparison{r.Comparison.TX, r.Comparison.RX} {
		if c.Status != "conflict" || *c.NetlinkKbps != 4270400 || *c.NativeKbps != 2402000 {
			t.Fatalf("conflict %+v", c)
		}
	}
	out, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\"mcs\"") || strings.Contains(string(out), "\"tx_phy\"") {
		t.Fatalf("invented PHY detail: %s", out)
	}
	for _, field := range []string{`"nl80211_sampled_at":"1970-01-01T00:16:39.999Z"`, `"sampled_at":"1970-01-01T00:16:40Z"`} {
		if !strings.Contains(string(out), field) {
			t.Fatalf("missing %s in %s", field, out)
		}
	}
	// An independent native RX match must never erase the TX discrepancy.
	r.Native.LastRXKbps = 4270400
	r.compare(now, false)
	if r.Comparison.TX.Status != "conflict" || r.Comparison.RX.Status != "match" {
		t.Fatalf("%+v", r.Comparison)
	}
}

func TestPeerRateComparisonBoundaries(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, tc := range []struct {
		name, status, reason string
		mutate               func(*peerRateReport)
		identityMismatch     bool
	}{
		{"unavailable native", "missing", "qsdk_rate", func(r *peerRateReport) { r.Native = nil }, false},
		{"missing nl80211", "missing", "nl80211_rate", func(r *peerRateReport) { r.TX = nil }, false},
		{"zero rate", "missing", "both_rates", func(r *peerRateReport) { r.TX = nil; r.Native.LastTXKbps = 0 }, false},
		{"no reported age", "uncomparable", "station_age_unreported", func(r *peerRateReport) { r.InactiveMs = nil }, false},
		{"idle", "stale", "station_idle_over_10s", func(r *peerRateReport) { *r.InactiveMs = 10001 }, false},
		{"old observation", "stale", "read_older_than_10s", func(r *peerRateReport) { r.Native.SampledAt = now.Add(-11 * time.Second) }, false},
		{"clock reversed", "uncomparable", "invalid_read_time", func(r *peerRateReport) { r.LastRead = now.Add(time.Second) }, false},
		{"missing timestamp", "uncomparable", "invalid_read_time", func(r *peerRateReport) { r.Native.SampledAt = time.Time{} }, false},
		{"different times", "uncomparable", "read_times_over_2s_apart", func(r *peerRateReport) { r.LastRead = now.Add(-2001 * time.Millisecond) }, false},
		{"different peer", "uncomparable", "identity_changed", func(r *peerRateReport) { r.Native.Peer = "ab" }, false},
		{"reused interface", "uncomparable", "identity_changed", func(r *peerRateReport) { r.Native = nil }, true},
		{"finer native precision", "within_resolution", "", func(r *peerRateReport) { r.Native.LastTXKbps = 15099 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			age := uint32(0)
			tx := uint32(150)
			r := peerRateReport{InactiveMs: &age, Interface: "ath1", Peer: "aa", TX: &tx, LastRead: now, Native: &peerstats.Rates{Interface: "ath1", Peer: "aa", SampledAt: now, LastTXKbps: 15000}}
			tc.mutate(&r)
			r.compare(now, tc.identityMismatch)
			c := r.Comparison.TX
			if c.Status != tc.status || c.Reason != tc.reason {
				t.Fatalf("got %+v", c)
			}
		})
	}
}

func TestPeerRateArchivedAlpha12Sample(t *testing.T) {
	data, err := os.ReadFile("../../docs/validation/evidence/t2-native-peer-rate-2026-11-30/root.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var r peerRateReport
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if r.Native == nil {
		t.Fatal("expected timestamped QSDK sample")
	}
	r.compare(r.Native.SampledAt, false)
	for _, direction := range []rateComparison{r.Comparison.TX, r.Comparison.RX} {
		if direction.Status != "uncomparable" || direction.Reason != "station_age_unreported" || *direction.NetlinkKbps != 6376000 || *direction.NativeKbps != 4323600 {
			t.Fatalf("archived alpha.12 sample %+v", direction)
		}
	}
}
