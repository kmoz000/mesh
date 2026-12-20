package sim

import (
	"reflect"
	"testing"
)

func sampleRoamGame() RoamGame {
	return RoamGame{
		Name: "wifi6-single-radio-roam", Seed: 7,
		Client: RoamClient{WiFiGeneration: 6, Radios: 1}, Event: "roam",
		Before:      RoamPath{CapacityMbps: []int64{1000}, DelayUS: []int64{1000}},
		After:       RoamPath{CapacityMbps: []int64{1000, 1000}, DelayUS: []int64{1000, 1000}},
		ActiveLinks: 1, DurationUS: 2_000_000, EventAtUS: 1_000_000,
		RecoveryUS: 80_000, PacketIntervalUS: 10_000, PacketBytes: 1500,
		QueuePackets: 64, BufferPackets: 64,
	}
}

func TestRoamGameMeasuresTrafficGapAndHopLatency(t *testing.T) {
	g := sampleRoamGame()
	r, err := RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Synthetic || r.Before.Delivered != 100 || r.Handoff.Delivered != 8 ||
		r.After.Delivered != 92 || r.Total.Dropped != 0 {
		t.Fatalf("unexpected delivery: %+v", r)
	}
	if r.Before.P50US != 1012 || r.After.P50US != 2024 ||
		r.ObservedTrafficGapUS <= g.RecoveryUS || r.ExcessTrafficGapUS <= 0 {
		t.Fatalf("latency or gap failed: before=%+v after=%+v gap=%d", r.Before, r.After, r.ObservedTrafficGapUS)
	}
	g.BufferPackets = 2
	r, err = RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if r.Handoff.Dropped != 6 || r.Handoff.Delivered != 2 || r.Total.Dropped != 6 {
		t.Fatalf("finite roam buffer not enforced: %+v", r.Handoff)
	}
}

func TestRoamGameMLOSurvivorAndSingleLinkLoss(t *testing.T) {
	g := sampleRoamGame()
	g.Name = "wifi7-mlo-link-survival"
	g.Client = RoamClient{WiFiGeneration: 7, Radios: 2, MLO: true}
	g.Event, g.ActiveLinks, g.SurvivingLinks = "link_loss", 2, 1
	g.Before = RoamPath{CapacityMbps: []int64{2000, 2000}, DelayUS: []int64{800, 800}}
	g.After = RoamPath{CapacityMbps: []int64{900, 900}, DelayUS: []int64{800, 800}}
	r, err := RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if r.EffectivePauseUS != 0 || r.Handoff.Generated != 0 || r.Total.Dropped != 0 ||
		r.ObservedTrafficGapUS >= g.RecoveryUS {
		t.Fatalf("surviving link did not preserve modeled traffic: %+v", r)
	}
	g.ActiveLinks, g.SurvivingLinks = 1, 0
	r, err = RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if r.EffectivePauseUS != g.RecoveryUS || r.Handoff.Generated != 8 ||
		r.ObservedTrafficGapUS <= g.RecoveryUS {
		t.Fatalf("single-link recovery not modeled: %+v", r)
	}
}

func TestRoamGameReproducibleAndCapabilityDriven(t *testing.T) {
	g := sampleRoamGame()
	g.JitterUS = 100
	a, err := RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same scenario changed trace")
	}
	g.Seed++
	c, err := RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(a.Packets, c.Packets) {
		t.Fatal("different seed did not change jitter trace")
	}
	g = sampleRoamGame()
	g.Client = RoamClient{WiFiGeneration: 7, Radios: 2, MLO: false}
	if _, err := RunRoamGame(g); err != nil {
		t.Fatal("Wi-Fi 7 without MLO must be valid:", err)
	}
	for _, bad := range []func(*RoamGame){
		func(g *RoamGame) { g.Client.MLO = true },
		func(g *RoamGame) { g.Event = "link_loss"; g.ActiveLinks = 2 },
		func(g *RoamGame) { g.Before.CapacityMbps = []int64{0} },
		func(g *RoamGame) { g.After.DelayUS = []int64{1000} },
		func(g *RoamGame) { g.BufferPackets = -1 },
		func(g *RoamGame) { g.PacketIntervalUS = 0 },
	} {
		g := sampleRoamGame()
		bad(&g)
		if _, err := RunRoamGame(g); err == nil {
			t.Fatalf("invalid scenario accepted: %+v", g)
		}
	}
}

func TestRoamGameDoesNotCreditOldQueuedPacketsAfterCutover(t *testing.T) {
	g := sampleRoamGame()
	g.DurationUS, g.EventAtUS, g.RecoveryUS = 200_000, 100_000, 20_000
	g.PacketIntervalUS = 1_000
	g.Before.CapacityMbps = []int64{1}
	r, err := RunRoamGame(g)
	if err != nil {
		t.Fatal(err)
	}
	cut := 0
	for _, p := range r.Packets {
		if p.DropReason == "old_path_cutover" {
			cut++
			if p.ArrivalUS != 0 {
				t.Fatal("cutover packet retained an arrival")
			}
		}
	}
	if cut == 0 || r.Total.Dropped < cut || r.ObservedTrafficGapUS <= g.RecoveryUS {
		t.Fatalf("old-path backlog incorrectly counted: cut=%d total=%+v gap=%d", cut, r.Total, r.ObservedTrafficGapUS)
	}
}
