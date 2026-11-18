package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/vendorie"
	"wantasticmesh/internal/wmproto"
)

func TestKstackMetricsAtomic(t *testing.T) {
	m := &kstackMetrics{}
	const goroutines = 8
	const increments = 1000
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < increments; i++ {
				m.NL80211Events.Add(1)
				m.StaConnects.Add(1)
				m.StaDisconnects.Add(1)
				m.CSAEvents.Add(1)
				m.DFSEvents.Add(1)
				m.VendorIEInjected.Add(1)
				m.SteeringSent.Add(1)
				m.CmdFramesSent.Add(1)
				m.VendorCmdsSent.Add(1)
			}
		}()
	}
	wg.Wait()
	want := int64(goroutines * increments)
	if v := m.NL80211Events.Load(); v != want {
		t.Fatalf("NL80211Events: got %d, want %d", v, want)
	}
	if v := m.StaConnects.Load(); v != want {
		t.Fatalf("StaConnects: got %d, want %d", v, want)
	}
	if v := m.StaDisconnects.Load(); v != want {
		t.Fatalf("StaDisconnects: got %d, want %d", v, want)
	}
	if v := m.CSAEvents.Load(); v != want {
		t.Fatalf("CSAEvents: got %d, want %d", v, want)
	}
	if v := m.DFSEvents.Load(); v != want {
		t.Fatalf("DFSEvents: got %d, want %d", v, want)
	}
	if v := m.VendorIEInjected.Load(); v != want {
		t.Fatalf("VendorIEInjected: got %d, want %d", v, want)
	}
	if v := m.SteeringSent.Load(); v != want {
		t.Fatalf("SteeringSent: got %d, want %d", v, want)
	}
	if v := m.CmdFramesSent.Load(); v != want {
		t.Fatalf("CmdFramesSent: got %d, want %d", v, want)
	}
	if v := m.VendorCmdsSent.Load(); v != want {
		t.Fatalf("VendorCmdsSent: got %d, want %d", v, want)
	}
}

func TestWriteKernelStackStatus(t *testing.T) {
	m := &kstackMetrics{}
	m.NL80211Events.Store(42)
	m.StaConnects.Store(5)
	m.StaDisconnects.Store(2)
	m.CSAEvents.Store(1)
	m.DFSEvents.Store(0)
	m.SteeringSent.Store(3)
	m.CmdFramesSent.Store(7)
	m.VendorCmdsSent.Store(11)

	hub := &eventHubState{
		NL80211Open:        true,
		NL80211Groups:      []string{"mlme", "scan", "regulatory"},
		HostapdInterfaces:  []string{"ath0", "ath1"},
		VendorIECount:      3,
		VendorIERole:       "controller",
		ChardevAvailable:   false,
		WmeshGenlAvailable: false,
	}

	// Wrap in an object so the output is valid JSON.
	w := &jsonWriter{}
	w.open("", '{')
	writeKernelStackStatus(w, m, hub)
	w.close('}')

	var doc struct {
		KernelStack struct {
			Phase1 struct {
				NL80211Events struct {
					Enabled        bool     `json:"enabled"`
					Groups         []string `json:"groups"`
					EventsReceived int64    `json:"eventsReceived"`
				} `json:"nl80211Events"`
				HostapdListener struct {
					Enabled        bool     `json:"enabled"`
					Interfaces     []string `json:"interfaces"`
					StaConnects    int64    `json:"staConnects"`
					StaDisconnects int64    `json:"staDisconnects"`
					CSAEvents      int64    `json:"csaEvents"`
					DFSEvents      int64    `json:"dfsEvents"`
				} `json:"hostapdListener"`
				VendorIE struct {
					Injected   bool   `json:"injected"`
					Interfaces int    `json:"interfaces"`
					Role       string `json:"role"`
					OUI        string `json:"oui"`
				} `json:"vendorIE"`
				Steering struct {
					Available    bool  `json:"available"`
					RequestsSent int64 `json:"requestsSent"`
				} `json:"steering"`
			} `json:"phase1"`
			Phase2 struct {
				TpacketRing struct {
					Available bool `json:"available"`
					Enabled   bool `json:"enabled"`
				} `json:"tpacketRing"`
				CmdFrame struct {
					Available  bool  `json:"available"`
					FramesSent int64 `json:"framesSent"`
				} `json:"cmdFrame"`
				VendorCmd struct {
					Available    bool  `json:"available"`
					RequestsSent int64 `json:"requestsSent"`
				} `json:"vendorCmd"`
				Chardev struct {
					Available bool   `json:"available"`
					Path      string `json:"path"`
				} `json:"chardev"`
				WmeshGenl struct {
					Available bool   `json:"available"`
					Family    string `json:"family"`
				} `json:"wmeshGenl"`
			} `json:"phase2"`
		} `json:"kernel_stack"`
	}
	if err := json.Unmarshal(w.b, &doc); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w.b)
	}

	ks := doc.KernelStack

	// phase1.nl80211Events
	if !ks.Phase1.NL80211Events.Enabled {
		t.Fatal("nl80211Events.enabled should be true")
	}
	if len(ks.Phase1.NL80211Events.Groups) != 3 || ks.Phase1.NL80211Events.Groups[0] != "mlme" {
		t.Fatalf("nl80211Events.groups: %v", ks.Phase1.NL80211Events.Groups)
	}
	if ks.Phase1.NL80211Events.EventsReceived != 42 {
		t.Fatalf("nl80211Events.eventsReceived: got %d, want 42", ks.Phase1.NL80211Events.EventsReceived)
	}

	// phase1.hostapdListener
	if !ks.Phase1.HostapdListener.Enabled {
		t.Fatal("hostapdListener.enabled should be true")
	}
	if len(ks.Phase1.HostapdListener.Interfaces) != 2 || ks.Phase1.HostapdListener.Interfaces[1] != "ath1" {
		t.Fatalf("hostapdListener.interfaces: %v", ks.Phase1.HostapdListener.Interfaces)
	}
	if ks.Phase1.HostapdListener.StaConnects != 5 || ks.Phase1.HostapdListener.StaDisconnects != 2 {
		t.Fatalf("hostapdListener sta: connects=%d disconnects=%d", ks.Phase1.HostapdListener.StaConnects, ks.Phase1.HostapdListener.StaDisconnects)
	}
	if ks.Phase1.HostapdListener.CSAEvents != 1 || ks.Phase1.HostapdListener.DFSEvents != 0 {
		t.Fatalf("hostapdListener events: csa=%d dfs=%d", ks.Phase1.HostapdListener.CSAEvents, ks.Phase1.HostapdListener.DFSEvents)
	}

	// phase1.vendorIE
	if !ks.Phase1.VendorIE.Injected || ks.Phase1.VendorIE.Interfaces != 3 || ks.Phase1.VendorIE.Role != "controller" || ks.Phase1.VendorIE.OUI != "03:57:4d" {
		t.Fatalf("vendorIE: %+v", ks.Phase1.VendorIE)
	}

	// phase1.steering
	if !ks.Phase1.Steering.Available || ks.Phase1.Steering.RequestsSent != 3 {
		t.Fatalf("steering: %+v", ks.Phase1.Steering)
	}

	// phase2.tpacketRing
	if !ks.Phase2.TpacketRing.Available || ks.Phase2.TpacketRing.Enabled {
		t.Fatalf("tpacketRing: %+v", ks.Phase2.TpacketRing)
	}

	// phase2.cmdFrame
	if !ks.Phase2.CmdFrame.Available || ks.Phase2.CmdFrame.FramesSent != 7 {
		t.Fatalf("cmdFrame: %+v", ks.Phase2.CmdFrame)
	}

	// phase2.vendorCmd
	if !ks.Phase2.VendorCmd.Available || ks.Phase2.VendorCmd.RequestsSent != 11 {
		t.Fatalf("vendorCmd: %+v", ks.Phase2.VendorCmd)
	}

	// phase2.chardev
	if ks.Phase2.Chardev.Available || ks.Phase2.Chardev.Path != "/dev/wmesh" {
		t.Fatalf("chardev: %+v", ks.Phase2.Chardev)
	}

	// phase2.wmeshGenl
	if ks.Phase2.WmeshGenl.Available || ks.Phase2.WmeshGenl.Family != "WMESH" {
		t.Fatalf("wmeshGenl: %+v", ks.Phase2.WmeshGenl)
	}
}

func TestWriteKernelStackStatusNil(t *testing.T) {
	// When both args are nil the section must be absent.
	w := &jsonWriter{}
	w.open("", '{')
	w.str("x", "y")
	writeKernelStackStatus(w, nil, nil)
	w.close('}')

	var doc map[string]any
	if err := json.Unmarshal(w.b, &doc); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w.b)
	}
	if _, exists := doc["kernel_stack"]; exists {
		t.Fatalf("kernel_stack should be absent when args are nil: %s", w.b)
	}

	// nil metrics, non-nil hub: also absent.
	w2 := &jsonWriter{}
	w2.open("", '{')
	writeKernelStackStatus(w2, nil, &eventHubState{})
	w2.close('}')
	var doc2 map[string]any
	if err := json.Unmarshal(w2.b, &doc2); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w2.b)
	}
	if _, exists := doc2["kernel_stack"]; exists {
		t.Fatal("kernel_stack should be absent when metrics is nil")
	}

	// non-nil metrics, nil hub: also absent (second guard).
	w3 := &jsonWriter{}
	w3.open("", '{')
	writeKernelStackStatus(w3, &kstackMetrics{}, nil)
	w3.close('}')
	var doc3 map[string]any
	if err := json.Unmarshal(w3.b, &doc3); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w3.b)
	}
	if _, exists := doc3["kernel_stack"]; exists {
		t.Fatal("kernel_stack should be absent when hub is nil")
	}
}

// TestWriteKernelStackStatusOUIMatchesVendorIE pins the hard-coded "oui"
// string in writeKernelStackStatus to the bytes vendorie actually puts on the
// air, so the two cannot drift apart silently.
func TestWriteKernelStackStatusOUIMatchesVendorIE(t *testing.T) {
	ie := vendorie.Build(vendorie.RoleController, [8]byte{}, vendorie.Capabilities{})
	want := fmt.Sprintf("%02x:%02x:%02x", ie[2], ie[3], ie[4])

	w := &jsonWriter{}
	w.open("", '{')
	writeKernelStackStatus(w, &kstackMetrics{}, &eventHubState{})
	w.close('}')

	var doc struct {
		KernelStack struct {
			Phase1 struct {
				VendorIE struct {
					OUI string `json:"oui"`
				} `json:"vendorIE"`
			} `json:"phase1"`
		} `json:"kernel_stack"`
	}
	if err := json.Unmarshal(w.b, &doc); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w.b)
	}
	if got := doc.KernelStack.Phase1.VendorIE.OUI; got != want {
		t.Fatalf("vendorIE.oui = %q, want %q (from vendorie.Build)", got, want)
	}
}

// TestWriteKernelStackStatusEscapesNames checks that interface and group
// names pass through the JSON string escaper (strItem), not raw.
func TestWriteKernelStackStatusEscapesNames(t *testing.T) {
	hub := &eventHubState{
		NL80211Groups:     []string{`ml"me`},
		HostapdInterfaces: []string{"ath\\0", "ath\n1"},
	}
	w := &jsonWriter{}
	w.open("", '{')
	writeKernelStackStatus(w, &kstackMetrics{}, hub)
	w.close('}')

	var doc struct {
		KernelStack struct {
			Phase1 struct {
				NL80211Events struct {
					Groups []string `json:"groups"`
				} `json:"nl80211Events"`
				HostapdListener struct {
					Interfaces []string `json:"interfaces"`
				} `json:"hostapdListener"`
			} `json:"phase1"`
		} `json:"kernel_stack"`
	}
	if err := json.Unmarshal(w.b, &doc); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w.b)
	}
	if g := doc.KernelStack.Phase1.NL80211Events.Groups; len(g) != 1 || g[0] != `ml"me` {
		t.Fatalf("groups round-trip: %q", g)
	}
	if i := doc.KernelStack.Phase1.HostapdListener.Interfaces; len(i) != 2 || i[0] != "ath\\0" || i[1] != "ath\n1" {
		t.Fatalf("interfaces round-trip: %q", i)
	}
}

func TestWriteKernelStackStatusEmptySlices(t *testing.T) {
	// Nil slices in hub must produce [] not null in JSON.
	m := &kstackMetrics{}
	hub := &eventHubState{}
	w := &jsonWriter{}
	w.open("", '{')
	writeKernelStackStatus(w, m, hub)
	w.close('}')

	var raw map[string]any
	if err := json.Unmarshal(w.b, &raw); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, w.b)
	}
	ks := raw["kernel_stack"].(map[string]any)
	p1 := ks["phase1"].(map[string]any)
	nl := p1["nl80211Events"].(map[string]any)
	groups := nl["groups"]
	// json.Unmarshal decodes [] as []any (non-nil), null as nil.
	if groups == nil {
		t.Fatal("nl80211Events.groups must be [] not null")
	}
	arr, ok := groups.([]any)
	if !ok || len(arr) != 0 {
		t.Fatalf("nl80211Events.groups: got %v, want []", groups)
	}
	hp := p1["hostapdListener"].(map[string]any)
	ifaces := hp["interfaces"]
	if ifaces == nil {
		t.Fatal("hostapdListener.interfaces must be [] not null")
	}
}

func TestControllerStatusJSONWithKernelStack(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	m := &kstackMetrics{}
	m.NL80211Events.Store(99)
	m.StaConnects.Store(10)
	hub := &eventHubState{
		NL80211Open:        true,
		NL80211Groups:      []string{"mlme", "scan"},
		HostapdInterfaces:  []string{"ath0"},
		VendorIECount:      2,
		VendorIERole:       "controller",
		ChardevAvailable:   true,
		WmeshGenlAvailable: true,
	}
	met := &ctrlMetrics{StartedAt: now}

	raw := controllerStatusJSON(
		wmproto.NodeID{0xaa}, wmproto.NetworkID{0x11}, nil, 0,
		nil, transport.Features{}, now, now.Add(-time.Hour),
		met, nil, m, hub,
	)

	var doc struct {
		Role        string `json:"role"`
		KernelStack struct {
			Phase1 struct {
				NL80211Events struct {
					Enabled        bool  `json:"enabled"`
					EventsReceived int64 `json:"eventsReceived"`
				} `json:"nl80211Events"`
				HostapdListener struct {
					Enabled     bool     `json:"enabled"`
					Interfaces  []string `json:"interfaces"`
					StaConnects int64    `json:"staConnects"`
				} `json:"hostapdListener"`
				VendorIE struct {
					Role string `json:"role"`
				} `json:"vendorIE"`
			} `json:"phase1"`
			Phase2 struct {
				Chardev struct {
					Available bool `json:"available"`
				} `json:"chardev"`
				WmeshGenl struct {
					Available bool `json:"available"`
				} `json:"wmeshGenl"`
			} `json:"phase2"`
		} `json:"kernel_stack"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, raw)
	}
	if doc.Role != "controller" {
		t.Fatalf("role: got %q, want controller", doc.Role)
	}
	if !doc.KernelStack.Phase1.NL80211Events.Enabled {
		t.Fatal("nl80211Events.enabled should be true")
	}
	if doc.KernelStack.Phase1.NL80211Events.EventsReceived != 99 {
		t.Fatalf("nl80211Events.eventsReceived: got %d, want 99", doc.KernelStack.Phase1.NL80211Events.EventsReceived)
	}
	if !doc.KernelStack.Phase1.HostapdListener.Enabled || doc.KernelStack.Phase1.HostapdListener.StaConnects != 10 {
		t.Fatalf("hostapdListener: enabled=%v staConnects=%d", doc.KernelStack.Phase1.HostapdListener.Enabled, doc.KernelStack.Phase1.HostapdListener.StaConnects)
	}
	if doc.KernelStack.Phase1.VendorIE.Role != "controller" {
		t.Fatalf("vendorIE.role: got %q", doc.KernelStack.Phase1.VendorIE.Role)
	}
	if !doc.KernelStack.Phase2.Chardev.Available || !doc.KernelStack.Phase2.WmeshGenl.Available {
		t.Fatalf("phase2: chardev=%v wmeshGenl=%v", doc.KernelStack.Phase2.Chardev.Available, doc.KernelStack.Phase2.WmeshGenl.Available)
	}
}

func TestAgentStatusJSONWithKernelStack(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	m := &kstackMetrics{}
	m.NL80211Events.Store(10)
	hub := &eventHubState{
		NL80211Open:   true,
		NL80211Groups: []string{"mlme"},
		VendorIERole:  "agent",
	}

	raw := agentStatusJSON(agentStatus{
		Self: wmproto.NodeID{0xcc}, Controller: wmproto.NodeID{0xaa}, ControllerAlive: true,
		TransportFeat: transport.Features{},
	}, now, now, nil, m, hub)

	var doc struct {
		Role        string `json:"role"`
		KernelStack struct {
			Phase1 struct {
				NL80211Events struct {
					EventsReceived int64 `json:"eventsReceived"`
				} `json:"nl80211Events"`
			} `json:"phase1"`
		} `json:"kernel_stack"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, raw)
	}
	if doc.Role != "agent" {
		t.Fatalf("role: got %q, want agent", doc.Role)
	}
	if doc.KernelStack.Phase1.NL80211Events.EventsReceived != 10 {
		t.Fatalf("eventsReceived: got %d, want 10", doc.KernelStack.Phase1.NL80211Events.EventsReceived)
	}
}
