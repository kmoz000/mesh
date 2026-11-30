package main

import (
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

// remoteReportStationVisible accepts only an authenticated, fresh report from
// the claimed parent, an AP BSSID in that same report, and the controller's
// separate boot-scoped child NodeID-to-STA-MAC binding. It is read-only
// visibility, never post-outcome proof: the hostapd cache can predate a trial.
func remoteReportStationVisible(parent controller.Node, child wmproto.NodeID,
	bssid [6]byte, bindings map[wmproto.NodeID][6]byte,
	now time.Time, maxAge time.Duration) bool {
	station, bound := bindings[child]
	if !bound || !validPathMAC(station) || !validPathMAC(bssid) ||
		parent.ID == (wmproto.NodeID{}) || parent.ID == child ||
		parent.Boot == (wmproto.BootID{}) || parent.Sequence == 0 ||
		!parent.HasPathTelemetry || !freshPathReport(parent, now, maxAge) ||
		parent.PathTelemetry.NumAPBSS < 0 || parent.PathTelemetry.NumAPBSS > len(parent.PathTelemetry.APBSS) ||
		parent.PathTelemetry.NumParentStations < 0 || parent.PathTelemetry.NumParentStations > len(parent.PathTelemetry.ParentStations) {
		return false
	}
	owned := 0
	for i := 0; i < parent.PathTelemetry.NumAPBSS; i++ {
		if parent.PathTelemetry.APBSS[i].BSSID == bssid {
			owned++
		}
	}
	if owned != 1 {
		return false
	}
	seen := 0
	for i := 0; i < parent.PathTelemetry.NumParentStations; i++ {
		p := parent.PathTelemetry.ParentStations[i]
		if p.StationMAC == station {
			if p.BSSID != bssid || now.Sub(parent.LastReport)+time.Duration(p.AgeMS)*time.Millisecond > 3*time.Second {
				return false
			}
			seen++
		}
	}
	return seen == 1
}
