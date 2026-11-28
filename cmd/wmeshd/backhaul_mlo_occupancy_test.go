package main

import (
	"testing"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/nl80211"
)

func TestForeignMLOStationBlocksDisjointFallbackUntilOldRadioIsFree(t *testing.T) {
	links := []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml0"},
		{Phy: 4, IfName: "wmbhml1"},
	}
	interfaces := []nl80211.Interface{
		{Name: "wmbhsta1", Wiphy: 2, Type: nl80211.InterfaceTypeStation}, // replacement 5 GHz fallback
		{Name: "wmbhsta0", Wiphy: 3, Type: nl80211.InterfaceTypeStation}, // old platform 6 GHz station
		{Name: "ath3", Wiphy: 4, Type: nl80211.InterfaceTypeAP},
	}
	if got := foreignMLOStation(interfaces, links, ""); got != "wmbhsta0" {
		t.Fatalf("occupied MLO radio = %q, want old 6 GHz station", got)
	}
	// The old station must not become exempt merely because it has the
	// conventional fallback name. Only an actually owned current station may
	// be passed as ownedSingle by the caller.
	if got := foreignMLOStation(interfaces, links, "wmbhsta1"); got != "wmbhsta0" {
		t.Fatalf("disjoint fallback exempted foreign station: %q", got)
	}
	interfaces = append(interfaces[:1], interfaces[2:]...)
	if got := foreignMLOStation(interfaces, links, ""); got != "" {
		t.Fatalf("free MLO radios reported occupied by %q", got)
	}
}

func TestForeignMLOStationAllowsOwnedSharedStationAndMLOLinks(t *testing.T) {
	links := []backhaul.MLOLinkConfig{{Phy: 3, IfName: "wmbhml0"}, {Phy: 4, IfName: "wmbhml1"}}
	interfaces := []nl80211.Interface{
		{Name: "wmbhsta0", Wiphy: 3, Type: nl80211.InterfaceTypeStation},
		{Name: "wmbhml0", Wiphy: 3, Type: nl80211.InterfaceTypeStation},
		{Name: "wmbhml1", Wiphy: 4, Type: nl80211.InterfaceTypeStation},
	}
	if got := foreignMLOStation(interfaces, links, "wmbhsta0"); got != "" {
		t.Fatalf("owned shared-radio station was not exempted: %q", got)
	}
	if got := foreignMLOStation(interfaces, links, ""); got != "wmbhsta0" {
		t.Fatalf("unowned shared-radio station was not detected: %q", got)
	}
	interfaces = append(interfaces, nl80211.Interface{Name: "other-sta", Wiphy: 4, Type: nl80211.InterfaceTypeStation})
	if got := foreignMLOStation(interfaces, links, "wmbhsta0"); got != "other-sta" {
		t.Fatalf("other station on partner radio was not detected: %q", got)
	}
}
