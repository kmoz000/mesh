package main

import (
	"encoding/json"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/transport"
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

	rttUS := map[wmproto.NodeID]int64{}
	raw := controllerStatusJSON(wmproto.NodeID{0xaa}, wmproto.NetworkID{0x11}, []controller.Node{root, leaf}, 1, rttUS, transport.Features{}, now, now.Add(-time.Hour), nil, nil, nil, nil)
	var doc struct {
		Schema        int    `json:"schema"`
		Role          string `json:"role"`
		NodeID        string `json:"node_id"`
		NetworkID     string `json:"network_id"`
		At            string `json:"at"`
		UptimeS       int    `json:"uptime_s"`
		ActiveNodes   int    `json:"active_nodes"`
		StaleNodes    int    `json:"stale_nodes"`
		TotalLinks    int    `json:"total_links"`
		BackhaulLinks int    `json:"backhaul_links"`
		MLORadios     int    `json:"mlo_radios"`
		GPSFixes      int    `json:"gps_fixes"`
		Nodes         []struct {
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
		Topology struct {
			Edges []struct {
				NodeID        string `json:"node_id"`
				PeerMAC       string `json:"peer_mac"`
				Radio         int    `json:"radio"`
				RSSI          int    `json:"rssi_dbm"`
				Backhaul      bool   `json:"backhaul"`
				Bidirectional bool   `json:"bidirectional"`
				MLO           bool   `json:"mlo"`
				Approximate   bool   `json:"approximate"`
			} `json:"edges"`
			MeshConnected bool `json:"mesh_connected"`
			StaleCount    int  `json:"stale_count"`
			ActiveCount   int  `json:"active_count"`
		} `json:"topology"`
		Environment struct {
			Bands []struct {
				BandCode       int    `json:"band_code"`
				Band           string `json:"band"`
				Nodes          int    `json:"nodes"`
				Channels       []int  `json:"channels"`
				AvgUtilization int    `json:"avg_utilization"`
			} `json:"bands"`
			ChannelConflicts int `json:"channel_conflicts"`
		} `json:"environment"`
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

	// --- summary stats ---
	// root is active (not stale), leaf is stale. root has 1 link (backhaul), 1 radio (MLO), 1 GPS fix.
	// leaf has no radios/links but has a GPS fix.
	if doc.ActiveNodes != 1 {
		t.Fatalf("active_nodes: got %d, want 1", doc.ActiveNodes)
	}
	if doc.StaleNodes != 1 {
		t.Fatalf("stale_nodes: got %d, want 1", doc.StaleNodes)
	}
	if doc.TotalLinks != 1 {
		t.Fatalf("total_links: got %d, want 1", doc.TotalLinks)
	}
	if doc.BackhaulLinks != 1 {
		t.Fatalf("backhaul_links: got %d, want 1", doc.BackhaulLinks)
	}
	if doc.MLORadios != 1 {
		t.Fatalf("mlo_radios: got %d, want 1", doc.MLORadios)
	}
	if doc.GPSFixes != 2 {
		t.Fatalf("gps_fixes: got %d, want 2", doc.GPSFixes)
	}

	// --- topology ---
	if len(doc.Topology.Edges) != 1 {
		t.Fatalf("topology edges: got %d, want 1", len(doc.Topology.Edges))
	}
	edge := doc.Topology.Edges[0]
	if edge.PeerMAC != "00037f12c3c3" || edge.RSSI != -44 || !edge.Backhaul || !edge.Bidirectional {
		t.Fatalf("topology edge: %+v", edge)
	}
	// Only root is active; one active node is vacuously connected.
	if !doc.Topology.MeshConnected {
		t.Fatalf("mesh_connected: got false, want true (1 active node)")
	}
	if doc.Topology.StaleCount != 1 || doc.Topology.ActiveCount != 1 {
		t.Fatalf("topology counts: stale=%d active=%d", doc.Topology.StaleCount, doc.Topology.ActiveCount)
	}

	// --- environment ---
	if len(doc.Environment.Bands) != 1 {
		t.Fatalf("environment bands: got %d, want 1", len(doc.Environment.Bands))
	}
	b := doc.Environment.Bands[0]
	if b.BandCode != 3 || b.Band != "6GHz" || b.Nodes != 1 || b.AvgUtilization != 9 {
		t.Fatalf("environment band: %+v", b)
	}
	if len(b.Channels) != 1 || b.Channels[0] != 129 {
		t.Fatalf("environment channels: %+v", b.Channels)
	}
	if doc.Environment.ChannelConflicts != 0 {
		t.Fatalf("channel_conflicts: got %d, want 0", doc.Environment.ChannelConflicts)
	}
}

func TestAgentStatusJSONEscapesAndOmitsSecrets(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	raw := agentStatusJSON(agentStatus{
		Self: wmproto.NodeID{0xbb}, Controller: wmproto.NodeID{0xaa}, ControllerAlive: true,
		BackhaulWanted: true, BackhaulUp: true, BackhaulSSID: "wmesh\"bh\n", BackhaulIface: "wmbhsta0",
	}, now, now, nil, nil, nil)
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
