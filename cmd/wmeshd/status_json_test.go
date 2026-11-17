package main

import (
	"encoding/json"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

func TestControllerStatusJSON(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	root := controller.Node{ID: wmproto.NodeID{0xaa}, Boot: wmproto.BootID{1}, Sequence: 7, LastSeen: now.Add(-2 * time.Second), LastReport: now.Add(-3 * time.Second), Reports: 4}
	root.Radios[0] = wmproto.RadioRecord{Index: 2, Band: 3, Channel: 129, Width: 320, TxPower: 12, Utilization: 9, Flags: wmproto.RadioBackhaul | wmproto.RadioMLO, MLDLink: 1}
	root.NumRadios = 1
	root.Links[0] = wmproto.LinkRecord{LocalRadio: 2, Peer: [6]byte{0, 3, 0x7f, 0x12, 0xc3, 0xc3}, RSSI: -44, AgeMs: 500, Confidence: 90, Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
	root.NumLinks = 1
	root.HasPosition = true
	root.Position = wmproto.PositionRecord{Lat: 260367200, Lon: -983441700, AltM: 30, Flags: wmproto.PositionValid}
	leaf := controller.Node{ID: wmproto.NodeID{0xbb}, Stale: true, LastSeen: now.Add(-90 * time.Second), LastReport: now.Add(-90 * time.Second)}
	leaf.HasPosition = true
	leaf.Position = wmproto.PositionRecord{Lat: 260365000, Lon: -983442500, Flags: wmproto.PositionValid}

	raw := controllerStatusJSON(wmproto.NodeID{0xaa}, wmproto.NetworkID{0x11}, []controller.Node{root, leaf}, 1, now, now.Add(-time.Hour))
	var doc struct {
		Schema    int    `json:"schema"`
		Role      string `json:"role"`
		NodeID    string `json:"node_id"`
		NetworkID string `json:"network_id"`
		At        string `json:"at"`
		UptimeS   int    `json:"uptime_s"`
		Nodes     []struct {
			ID     string `json:"id"`
			Stale  bool   `json:"stale"`
			AgeS   int    `json:"age_s"`
			Radios []struct {
				Band     string `json:"band"`
				Channel  int    `json:"channel"`
				WidthMHz int    `json:"width_mhz"`
				Backhaul bool   `json:"backhaul"`
				MLO      bool   `json:"mlo"`
				MLDLink  int    `json:"mld_link"`
			} `json:"radios"`
			Links []struct {
				PeerMAC       string `json:"peer_mac"`
				RSSI          int    `json:"rssi_dbm"`
				Backhaul      bool   `json:"backhaul"`
				Bidirectional bool   `json:"bidirectional"`
			} `json:"links"`
			Position struct {
				Fix bool    `json:"fix"`
				Lat float64 `json:"lat"`
			} `json:"position"`
		} `json:"nodes"`
		Distances []struct {
			Meters float64 `json:"meters"`
		} `json:"distances"`
		Plan struct {
			Heals []struct {
				Node   string `json:"node"`
				Kind   string `json:"kind"`
				Reason string `json:"reason"`
			} `json:"heals"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("status is not valid JSON: %v\n%s", err, raw)
	}
	if doc.Schema != 1 || doc.Role != "controller" || doc.UptimeS != 3600 || doc.At != "2026-11-17T12:00:00Z" || len(doc.NodeID) != 32 || len(doc.NetworkID) != 16 {
		t.Fatalf("header: %+v", doc)
	}
	if len(doc.Nodes) != 2 || doc.Nodes[0].AgeS != 2 || !doc.Nodes[1].Stale {
		t.Fatalf("nodes: %+v", doc.Nodes)
	}
	r := doc.Nodes[0].Radios[0]
	if r.Band != "6GHz" || r.Channel != 129 || r.WidthMHz != 320 || !r.Backhaul || !r.MLO || r.MLDLink != 1 {
		t.Fatalf("radio: %+v", r)
	}
	l := doc.Nodes[0].Links[0]
	if l.PeerMAC != "00037f12c3c3" || l.RSSI != -44 || !l.Backhaul || !l.Bidirectional {
		t.Fatalf("link: %+v", l)
	}
	if !doc.Nodes[0].Position.Fix || doc.Nodes[0].Position.Lat != 26.03672 {
		t.Fatalf("position: %+v", doc.Nodes[0].Position)
	}
	if len(doc.Distances) != 1 || doc.Distances[0].Meters < 20 || doc.Distances[0].Meters > 30 {
		t.Fatalf("distance: %+v", doc.Distances)
	}
	if len(doc.Plan.Heals) == 0 {
		t.Fatalf("a stale node must appear in the heal plan: %s", raw)
	}
}

func TestAgentStatusJSONEscapesAndOmitsSecrets(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	raw := agentStatusJSON(agentStatus{
		Self: wmproto.NodeID{0xbb}, Controller: wmproto.NodeID{0xaa}, ControllerAlive: true,
		BackhaulWanted: true, BackhaulUp: true, BackhaulSSID: "wmesh\"bh\n", BackhaulIface: "wmbhsta0",
	}, now, now)
	var doc struct {
		Role       string `json:"role"`
		Controller struct {
			ID    string `json:"id"`
			Alive bool   `json:"alive"`
		} `json:"controller"`
		Backhaul struct {
			Managed   bool   `json:"managed"`
			Up        bool   `json:"up"`
			SSID      string `json:"ssid"`
			Interface string `json:"interface"`
		} `json:"backhaul"`
		Radios []any `json:"radios"`
		Links  []any `json:"links"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("status is not valid JSON: %v\n%s", err, raw)
	}
	if doc.Role != "agent" || !doc.Controller.Alive || !doc.Backhaul.Up || doc.Backhaul.SSID != "wmesh\"bh\n" || doc.Backhaul.Interface != "wmbhsta0" {
		t.Fatalf("agent status: %+v", doc)
	}
	if doc.Radios == nil || doc.Links == nil {
		t.Fatalf("empty lists must be [] not null: %s", raw)
	}
}
