//go:build linux

package main

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/pathtelemetry"
)

func TestSlowConnectWindow(t *testing.T) {
	path := parentServicePath{link: new(backhaul.Link), association: backhaul.ParentAssociation{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, SSID: "mesh", FrequencyMHz: 5745}, source: netip.MustParseAddr("192.0.2.2"), destination: netip.MustParseAddrPort("192.0.2.1:8080")}
	t0 := time.Unix(100, 0)
	var w slowConnectWindow
	w.record(path, 10, t0, 16*time.Millisecond, nil)
	w.record(path, 10, t0.Add(2*time.Second), 11*time.Millisecond+999*time.Microsecond, nil)
	if w.evidence(t0.Add(2 * time.Second)).Valid() {
		t.Fatal("accepted two handshakes")
	}
	w.record(path, 10, t0.Add(4*time.Second), 35*time.Millisecond, nil)
	at := t0.Add(4*time.Second + 10*time.Microsecond)
	want := pathtelemetry.SlowServiceEvidence{Samples: 3, BudgetMS: 10, MinConnectMS: 11, OldestAgeMS: 4001}
	if got := w.evidence(at); got != want {
		t.Fatalf("%+v want %+v", got, want)
	}
	if got := w.evidence(t0.Add(6*time.Second + 1)); got.Valid() {
		t.Fatal("expired window", got)
	}
	for _, tc := range []struct {
		name   string
		change func(*parentServicePath)
	}{
		{"link", func(k *parentServicePath) { k.link = new(backhaul.Link) }},
		{"BSSID", func(k *parentServicePath) { k.association.BSSID[5]++ }},
		{"source", func(k *parentServicePath) { k.source = netip.MustParseAddr("192.0.2.7") }},
		{"port", func(k *parentServicePath) { k.destination = netip.MustParseAddrPort("192.0.2.1:8081") }},
		{"bridge", func(k *parentServicePath) { k.bridge = "br-guest" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k, next := path, w
			tc.change(&k)
			next.record(k, 10, t0.Add(6*time.Second), 20*time.Millisecond, nil)
			if next.evidence(t0.Add(6 * time.Second)).Valid() {
				t.Fatal("mixed paths")
			}
		})
	}
	for _, tc := range []struct {
		name  string
		delay time.Duration
		cause error
	}{
		{"failure", 20 * time.Millisecond, context.DeadlineExceeded},
		{"under budget after flooring", 10*time.Millisecond + 999*time.Microsecond, nil},
		{"timeout", time.Second, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := w
			next.record(path, 10, t0.Add(6*time.Second), tc.delay, tc.cause)
			if next.count != 0 {
				t.Fatal(next)
			}
		})
	}
}
