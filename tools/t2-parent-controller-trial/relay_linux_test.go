//go:build linux

package main

import (
	"reflect"
	"testing"
)

func TestRelayUsesOnlyRenderedParentFlags(t *testing.T) {
	r := &relaySpec{Station: "mesh-sta", RootIP: "198.18.0.1", SourceIP: "198.18.0.2"}
	s := spec{Relay: r}
	want := []string{"-protocol-v3-experimental", "-parent-trial-experimental", "-parent-trial-discovered-target-experimental", "-parent-trial-root-ip", r.RootIP, "-parent-trial-discover-source"}
	if !reflect.DeepEqual(s.extraArgs(), want) {
		t.Fatalf("unexpected flags %q", s.extraArgs())
	}
	r.Marker = "/tmp/stage/parent-owner"
	want = append(want, "-parent-trial-owner-marker", r.Marker)
	if !reflect.DeepEqual(s.extraArgs(), want) {
		t.Fatal("explicit marker form differs")
	}
	if !reflect.DeepEqual((spec{}).extraArgs(), addArgs) {
		t.Fatal("controller arguments changed")
	}
}

func TestRelayPinsPhysicalRegistrationAndRoute(t *testing.T) {
	r := relaySpec{Station: "mesh-sta", RootIP: "198.18.0.1", SourceIP: "198.18.0.2"}
	i := instance{Command: []string{live, "agent", "-net", "0102030405060708", "-controller-id", "10000000000000000000000000000001", "-key-file", "/etc/wmeshd/control.key", "-key-id", "1", "-status", status, "-id", "20000000000000000000000000000002"},
		Env: map[string]string{"WMESH_AP_MODE": "relay", "WMESH_BACKHAUL_FREQ": "6555", "WMESH_BACKHAUL_KEY_FILE": "/etc/wmeshd/bh.key", "WMESH_BACKHAUL_MLO_FREQS": "6555 6715", "WMESH_BACKHAUL_MLO_RADIOS": "wifi2 wifi3", "WMESH_BACKHAUL_MLO_SSID": "qa-mlo", "WMESH_BACKHAUL_ORPHAN_TAKEOVER": "1", "WMESH_BACKHAUL_RADIO": "wifi3", "WMESH_BACKHAUL_ROUTE_ADDR": "198.18.0.2/30", "WMESH_BACKHAUL_ROUTE_GW": "198.18.0.1", "WMESH_BACKHAUL_ROUTE_METRIC": "900", "WMESH_BACKHAUL_SSID": "qa", "WMESH_BACKHAUL_STA_IF": "mesh-sta", "WMESH_GPS": "1", "WMESH_QCA_RSSI_MAGNITUDE": "1"}}
	i.Respawn.Timeout = 5
	i.Respawn.Retry = 5
	if err := r.registration(i); err != nil {
		t.Fatal(err)
	}
	changed := r
	changed.SourceIP = "198.18.0.3"
	if changed.registration(i) == nil {
		t.Fatal("substituted source accepted")
	}
	delete(i.Env, "WMESH_BACKHAUL_MLO_SSID")
	if r.registration(i) == nil {
		t.Fatal("partially lost MLO accepted")
	}
	r.SingleOnly = true
	if r.registration(i) == nil {
		t.Fatal("MLO settings unexpectedly discarded for single-only mode")
	}
}
