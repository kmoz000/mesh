package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestRemoteParentStationVisibilityRequiresBindingAndFreshOwnedAP(t *testing.T) {
	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	child, parentID := wmproto.NodeID{2}, wmproto.NodeID{3}
	bssid, sta := [6]byte{2, 1, 2, 3, 4, 5}, [6]byte{2, 6, 7, 8, 9, 10}
	parent := controller.Node{ID: parentID, Boot: wmproto.BootID{1}, Sequence: 7,
		LastReport: now.Add(-time.Second), HasPathTelemetry: true}
	parent.PathTelemetry.NumAPBSS = 1
	parent.PathTelemetry.APBSS[0] = pathtelemetry.APBSS{BSSID: bssid, FrequencyMHz: 5955, SSID: "wmesh-bh"}
	parent.PathTelemetry.NumParentStations = 1
	parent.PathTelemetry.ParentStations[0] = pathtelemetry.ParentStation{BSSID: bssid, StationMAC: sta, AgeMS: 200}
	bindings := map[wmproto.NodeID][6]byte{child: sta}
	visible := func() bool { return remoteReportStationVisible(parent, child, bssid, bindings, now, 3*time.Second) }
	if !visible() {
		t.Fatal("fresh authenticated bound station hidden")
	}
	delete(bindings, child)
	if visible() {
		t.Fatal("unbound station accepted")
	}
	bindings[child] = sta
	parent.PathTelemetry.ParentStations[0].StationMAC[5]++
	if visible() {
		t.Fatal("wrong station MAC accepted")
	}
	parent.PathTelemetry.ParentStations[0].StationMAC = sta
	parent.PathTelemetry.ParentStations[0].AgeMS = 4000
	if visible() {
		t.Fatal("stale AP readback accepted")
	}
	parent.PathTelemetry.ParentStations[0].AgeMS = 200
	parent.LastReport = now.Add(-4 * time.Second)
	if visible() {
		t.Fatal("stale parent report accepted")
	}
	parent.LastReport = now.Add(-time.Second)
	parent.PathTelemetry.APBSS[0].BSSID[5]++
	if visible() {
		t.Fatal("station for unowned AP accepted")
	}
	parent.PathTelemetry.APBSS[0].BSSID = bssid
	parent.Boot = wmproto.BootID{}
	if visible() {
		t.Fatal("unbound report boot accepted")
	}
}
