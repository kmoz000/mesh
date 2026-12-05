package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

func TestLinkTelemetryShowsModelCounterValidity(t *testing.T) {
	var w jsonWriter
	w.open("", '{')
	writeLinkTelemetry(&w, []linkTelemetry{{
		Peer: [6]byte{2, 3, 4, 5, 6, 7}, TxBytes: 1234, RxBytes: 5678,
		TxBytesBits: 32, RxBytesBits: 32, ModelSampleComplete: false,
	}})
	w.close('}')
	var doc struct {
		Links []struct {
			TxBytesBits         int     `json:"tx_bytes_bits"`
			RxBytesBits         int     `json:"rx_bytes_bits"`
			SignalAvailable     bool    `json:"signal_available"`
			TxDurationAvailable bool    `json:"tx_duration_available"`
			RxDurationAvailable bool    `json:"rx_duration_available"`
			TxDurationUS        *uint64 `json:"tx_duration_us"`
			RxDurationUS        *uint64 `json:"rx_duration_us"`
			ModelSampleComplete bool    `json:"model_sample_complete"`
		} `json:"link_telemetry"`
	}
	if err := json.Unmarshal(w.b, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Links) != 1 || doc.Links[0].TxBytesBits != 32 || doc.Links[0].RxBytesBits != 32 ||
		doc.Links[0].SignalAvailable || doc.Links[0].TxDurationAvailable || doc.Links[0].RxDurationAvailable ||
		doc.Links[0].TxDurationUS != nil || doc.Links[0].RxDurationUS != nil || doc.Links[0].ModelSampleComplete {
		t.Fatalf("counter validity not reported: %+v", doc.Links)
	}
	var complete jsonWriter
	complete.open("", '{')
	writeLinkTelemetry(&complete, []linkTelemetry{{HaveSignal: true, HaveTxDuration: true,
		HaveRxDuration: true, TxDurationUs: 123, RxDurationUs: 456}})
	complete.close('}')
	var withDurations struct {
		Links []struct {
			SignalAvailable bool   `json:"signal_available"`
			TxDurationUS    uint64 `json:"tx_duration_us"`
			RxDurationUS    uint64 `json:"rx_duration_us"`
		} `json:"link_telemetry"`
	}
	if err := json.Unmarshal(complete.b, &withDurations); err != nil ||
		len(withDurations.Links) != 1 || !withDurations.Links[0].SignalAvailable ||
		withDurations.Links[0].TxDurationUS != 123 || withDurations.Links[0].RxDurationUS != 456 {
		t.Fatalf("duration readback lost: %+v, %v", withDurations, err)
	}
}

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
			MeshConnected bool   `json:"mesh_connected"`
			Basis         string `json:"mesh_connected_basis"`
			StaleCount    int    `json:"stale_count"`
			ActiveCount   int    `json:"active_count"`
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
	if doc.Topology.Basis != "fresh_bidirectional_backhaul_reports" {
		t.Fatalf("mesh_connected basis: %q", doc.Topology.Basis)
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

func TestMeshConnectedThroughSharedControllerAP(t *testing.T) {
	peer := [6]byte{2, 3, 0x7f, 0x12, 0xfe, 0xf0}
	flags := wmproto.LinkBackhaul | wmproto.LinkBidirectional
	nodes := []controller.Node{{ID: wmproto.NodeID{0x39}}, {ID: wmproto.NodeID{0x51}}}
	for i := range nodes {
		nodes[i].Links[0] = wmproto.LinkRecord{Peer: peer, Flags: flags, Confidence: 200}
		nodes[i].NumLinks = 1
	}
	if !meshConnected(nodes) {
		t.Fatal("two active agents on the same controller AP must be connected")
	}
	nodes[1].Links[0].Peer[5]++
	if meshConnected(nodes) {
		t.Fatal("different, unreported backhaul peers must not be joined")
	}
	nodes[1].Links[0].Peer = peer
	nodes[1].Links[0].Flags = wmproto.LinkBackhaul | wmproto.LinkApprox
	if meshConnected(nodes) {
		t.Fatal("an approximate one-way observation must not establish connectivity")
	}
	nodes[1].Links[0].Flags = flags
	nodes[1].Links[0].AgeMs = 10_001
	if !meshConnected(nodes) {
		t.Fatal("station inactivity must not make a fresh associated report stale")
	}
	nodes[1].Links[0].Confidence = 32
	if meshConnected(nodes) {
		t.Fatal("a low-confidence observation must not establish connectivity")
	}
	nodes[1].Links[0].Confidence = 90
	nodes[1].TelemetryStale = true
	if meshConnected(nodes) {
		t.Fatal("stale telemetry must not establish connectivity")
	}
}

func TestMeshConnectedRejectsStalePeerIdentity(t *testing.T) {
	peer := [6]byte{2, 3, 0x7f, 0x12, 0x51, 0x51}
	nodes := []controller.Node{{ID: wmproto.NodeID{0x39}}, {ID: wmproto.NodeID{0x51}, TelemetryStale: true}}
	nodes[0].Links[0] = wmproto.LinkRecord{
		Peer: peer, Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional, Confidence: 200,
	}
	nodes[0].NumLinks = 1
	nodes[1].Radios[0].MAC = peer
	nodes[1].NumRadios = 1
	if meshConnected(nodes) {
		t.Fatal("a fresh direct report cannot join a telemetry-stale peer")
	}
}

func TestAgentStatusJSONEscapesAndOmitsSecrets(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	raw := agentStatusJSON(agentStatus{
		Self: wmproto.NodeID{0xbb}, Controller: wmproto.NodeID{0xaa}, ControllerAlive: true,
		BackhaulWanted: true, BackhaulUp: true, BackhaulSSID: "wmesh\"bh\n", BackhaulIface: "wmbhsta0",
		UplinkManaged: true, UplinkBridge: "br-lan", UplinkWired: "eth1", UplinkMesh: "wmbhsta0", UplinkSelected: "wmbhsta0",
		RouteManaged: true, RouteAddress: "10.98.98.2/30", RouteGateway: "10.98.98.1",
		RouteMLO: "wmbhmld0", RouteSingle: "wmbhsta0", RouteSelected: "wmbhsta0",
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
		Uplink struct {
			Managed  bool   `json:"managed"`
			Bridge   string `json:"bridge"`
			Wired    string `json:"wired_interface"`
			Mesh     string `json:"mesh_interface"`
			Selected string `json:"selected"`
		} `json:"uplink"`
		BackhaulRoute struct {
			Managed  bool   `json:"managed"`
			Address  string `json:"address"`
			Gateway  string `json:"gateway"`
			MLO      string `json:"mlo_interface"`
			Single   string `json:"single_interface"`
			Selected string `json:"selected"`
		} `json:"backhaul_route"`
		Radios []any `json:"radios"`
		Links  []any `json:"links"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("status is not valid JSON: %v\n%s", err, raw)
	}
	if doc.Role != "agent" || !doc.Controller.Alive || !doc.Backhaul.Up || doc.Backhaul.SSID != "wmesh\"bh\n" || doc.Backhaul.Interface != "wmbhsta0" {
		t.Fatalf("agent status: %+v", doc)
	}
	if !doc.Uplink.Managed || doc.Uplink.Bridge != "br-lan" || doc.Uplink.Wired != "eth1" || doc.Uplink.Mesh != "wmbhsta0" || doc.Uplink.Selected != "wmbhsta0" {
		t.Fatalf("agent uplink status: %+v", doc.Uplink)
	}
	if !doc.BackhaulRoute.Managed || doc.BackhaulRoute.Address != "10.98.98.2/30" || doc.BackhaulRoute.Gateway != "10.98.98.1" ||
		doc.BackhaulRoute.MLO != "wmbhmld0" || doc.BackhaulRoute.Single != "wmbhsta0" || doc.BackhaulRoute.Selected != "wmbhsta0" {
		t.Fatalf("agent routed backhaul status: %+v", doc.BackhaulRoute)
	}
	if doc.Radios == nil || doc.Links == nil {
		t.Fatalf("empty lists must be [] not null: %s", raw)
	}
}

func TestAgentStatusJSONShowsPartialMLOAndSingleFallback(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	status := agentStatus{
		BackhaulWanted: true, BackhaulUp: true, BackhaulSSID: "wmesh-bh",
		BackhaulIface: "wmbhmld0", BackhaulPath: "mlo", MLOConfigured: true,
		MLOLinks: 2, MLOPrimary: "wmbhml0", MLOActive: []string{"wmbhml0"},
		MLOStandbyConfigured: true, MLOStandbyReady: true, MLOStandbyAgeMs: 1200,
	}
	type mloView struct {
		ConfiguredLinks  int      `json:"configured_links"`
		ActiveLinks      int      `json:"active_links"`
		Degraded         bool     `json:"degraded"`
		PrimaryInterface string   `json:"primary_interface"`
		ActiveInterfaces []string `json:"active_interfaces"`
		Standby          struct {
			Configured bool  `json:"configured"`
			Ready      bool  `json:"ready"`
			AgeMs      int64 `json:"last_confirmed_age_ms"`
		} `json:"standby"`
	}
	type statusView struct {
		Schema   int `json:"schema"`
		Backhaul struct {
			Up           bool    `json:"up"`
			Interface    string  `json:"interface"`
			SelectedPath string  `json:"selected_path"`
			MLO          mloView `json:"mlo"`
		} `json:"backhaul"`
	}
	// Decode by the public field names, including the nested MLO object.
	decode := func(s agentStatus) statusView {
		t.Helper()
		var doc statusView
		if err := json.Unmarshal(agentStatusJSON(s, now, now, nil, nil, nil), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	partial := decode(status)
	if partial.Schema != statusSchema || !partial.Backhaul.Up || partial.Backhaul.Interface != "wmbhmld0" ||
		partial.Backhaul.SelectedPath != "mlo" || partial.Backhaul.MLO.ConfiguredLinks != 2 ||
		partial.Backhaul.MLO.ActiveLinks != 1 || !partial.Backhaul.MLO.Degraded ||
		partial.Backhaul.MLO.PrimaryInterface != "wmbhml0" ||
		!partial.Backhaul.MLO.Standby.Configured || !partial.Backhaul.MLO.Standby.Ready ||
		partial.Backhaul.MLO.Standby.AgeMs != 1200 ||
		len(partial.Backhaul.MLO.ActiveInterfaces) != 1 || partial.Backhaul.MLO.ActiveInterfaces[0] != "wmbhml0" {
		t.Fatalf("partial MLO status: %+v", partial)
	}
	status.BackhaulIface, status.BackhaulPath = "wmbhsta0", "single"
	status.MLOPrimary, status.MLOActive = "", nil
	status.MLOStandbyReady = false
	fallback := decode(status)
	if !fallback.Backhaul.Up || fallback.Backhaul.SelectedPath != "single" ||
		fallback.Backhaul.Interface != "wmbhsta0" || fallback.Backhaul.MLO.ActiveLinks != 0 ||
		fallback.Backhaul.MLO.Degraded || fallback.Backhaul.MLO.PrimaryInterface != "" ||
		fallback.Backhaul.MLO.Standby.Ready ||
		fallback.Backhaul.MLO.ActiveInterfaces == nil {
		t.Fatalf("fallback status: %+v", fallback)
	}
}

// TestAgentStatusRadiosCarryMACAndIface checks that the agent's own radios
// carry "mac" (12 lowercase hex, from sysfs) and "iface", with the phy MAC as
// the fallback when the radio has no netdev.
func TestAgentStatusRadiosCarryMACAndIface(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("sys/class/net/ath0/address", "E0:5D:54:12:34:56\n")
	mustWrite("sys/class/ieee80211/phy1/macaddress", "e0:5d:54:ab:cd:ef\n")

	recs := []wmproto.RadioRecord{{Index: 0, Band: 2, Channel: 36, Width: 80}, {Index: 1, Band: 1, Channel: 6, Width: 20}, {Index: 7}}
	radios := []radio.Radio{{Index: 1, Phy: "phy1"}, {Index: 0, Phy: "phy0", Netdev: "ath0"}}
	idents := radioIdentsFor(root, recs, radios)

	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	raw := agentStatusJSON(agentStatus{Self: wmproto.NodeID{0xbb}, Radios: recs, RadioIdents: idents},
		now, now, nil, &kstackMetrics{}, &eventHubState{})
	var doc struct {
		Radios []map[string]any `json:"radios"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("status is not valid JSON: %v\n%s", err, raw)
	}
	want := []struct{ iface, mac string }{{"ath0", "e05d54123456"}, {"", "e05d54abcdef"}, {"", ""}}
	if len(doc.Radios) != len(want) {
		t.Fatalf("radios: %s", raw)
	}
	for i, w := range want {
		r := doc.Radios[i]
		iface, ok1 := r["iface"].(string)
		mac, ok2 := r["mac"].(string)
		if !ok1 || !ok2 || iface != w.iface || mac != w.mac {
			t.Fatalf("radio %d: iface=%v mac=%v, want %q %q", i, r["iface"], r["mac"], w.iface, w.mac)
		}
	}
}

func TestControllerStatusNodeRadiosHaveEmptyMAC(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	nd := controller.Node{ID: wmproto.NodeID{0xbb}, LastSeen: now, LastReport: now}
	nd.Radios[0] = wmproto.RadioRecord{Index: 0, Band: 2, Channel: 36}
	nd.NumRadios = 1
	raw := controllerStatusJSON(wmproto.NodeID{0xaa}, wmproto.NetworkID{0x11}, []controller.Node{nd}, 1, nil, transport.Features{}, now, now, nil, nil, nil, nil)
	var doc struct {
		Nodes []struct {
			Radios []map[string]any `json:"radios"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("status is not valid JSON: %v\n%s", err, raw)
	}
	r := doc.Nodes[0].Radios[0]
	if r["mac"] != "" || r["iface"] != "" {
		t.Fatalf("controller node radio must carry empty mac/iface keys: %v", r)
	}
}

func TestNormalizeMAC(t *testing.T) {
	cases := map[string]string{
		"E0:5D:54:12:34:56\n": "e05d54123456",
		"e0-5d-54-12-34-56":   "e05d54123456",
		"e05d54123456":        "e05d54123456",
		"00:00:00:00:00:00":   "",
		"e0:5d:54:12:34":      "",
		"e0:5d:54:12:34:56:7": "",
		"zz:5d:54:12:34:56":   "",
		"":                    "",
	}
	for in, want := range cases {
		if got := normalizeMAC(in); got != want {
			t.Errorf("normalizeMAC(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestKernelStackSummaryKeys pins the stable "kernel_stack" summary the
// management agent reads.
func TestKernelStackSummaryKeys(t *testing.T) {
	m := &kstackMetrics{}
	m.SteeringSent.Store(3)
	m.BTMResponses.Store(4)
	m.BTMAccepts.Store(2)
	m.BTMRejects.Store(2)
	m.VendorIEInjected.Store(2)
	for _, requested := range []bool{true, false} {
		hub := &eventHubState{HostapdInterfaces: []string{"ath0"}, SteeringRequested: requested, VendorIECount: 2}
		now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
		raw := agentStatusJSON(agentStatus{}, now, now, nil, m, hub)
		var doc struct {
			KernelStack *struct {
				Steering *struct {
					Available          *bool   `json:"available"`
					Enabled            *bool   `json:"enabled"`
					OptInRequested     *bool   `json:"opt_in_requested"`
					BackhaulRelocation string  `json:"backhaul_relocation"`
					ClientRoaming      string  `json:"client_roaming"`
					Sent               *uint64 `json:"sent"`
					Responses          *uint64 `json:"responses_observed"`
					Accepted           *uint64 `json:"accepted_observed"`
					Rejected           *uint64 `json:"rejected_observed"`
				} `json:"steering"`
				VendorIE *struct {
					Injected *uint64 `json:"injected"`
				} `json:"vendor_ie"`
				Phase1 map[string]any `json:"phase1"`
				Phase2 map[string]any `json:"phase2"`
			} `json:"kernel_stack"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("status is not valid JSON: %v\n%s", err, raw)
		}
		ks := doc.KernelStack
		if ks == nil || ks.Steering == nil || ks.VendorIE == nil || ks.Phase1 == nil || ks.Phase2 == nil {
			t.Fatalf("kernel_stack sections missing: %s", raw)
		}
		s := ks.Steering
		if s.Available == nil || !*s.Available || s.Enabled == nil || *s.Enabled ||
			s.OptInRequested == nil || *s.OptInRequested != requested || s.Sent == nil || *s.Sent != 3 {
			t.Fatalf("kernel_stack.steering: %s", raw)
		}
		if s.BackhaulRelocation != "deferred_to_verified_parent_trial" {
			t.Fatalf("kernel_stack.steering backhaul relocation contract: %s", raw)
		}
		wantMode := "disabled"
		if requested {
			wantMode = "waiting_for_fronthaul_interfaces"
		}
		if s.ClientRoaming != wantMode {
			t.Fatalf("kernel_stack.steering client roaming contract: %s", raw)
		}
		if s.Responses == nil || *s.Responses != 4 || s.Accepted == nil || *s.Accepted != 2 || s.Rejected == nil || *s.Rejected != 2 {
			t.Fatalf("kernel_stack.steering observed responses: %s", raw)
		}
		if ks.VendorIE.Injected == nil || *ks.VendorIE.Injected != 2 {
			t.Fatalf("kernel_stack.vendor_ie: %s", raw)
		}
	}
}

func TestSteeringEnabledEnv(t *testing.T) {
	for v, want := range map[string]bool{"": false, "1": true, "true": true, "on": true, "0": false, "off": false, "FALSE": false} {
		t.Setenv("WMESH_STEERING", v)
		if got := steeringEnabled(); got != want {
			t.Errorf("WMESH_STEERING=%q: got %v, want %v", v, got, want)
		}
	}
}
