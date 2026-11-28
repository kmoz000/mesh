package main

import (
	"testing"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/wmproto"
)

func TestPlanForRequiresFreshVerifiedBackhaul(t *testing.T) {
	base := controller.Node{ID: wmproto.NodeID{1}}
	base.Radios[0] = wmproto.RadioRecord{Index: 2, Band: 3, Channel: 129, Width: 160, Flags: wmproto.RadioBackhaul}
	base.NumRadios = 1
	base.Links[0] = wmproto.LinkRecord{
		LocalRadio: 2, Peer: [6]byte{2, 3, 4, 5, 6, 7}, RSSI: -80,
		AgeMs: 65000, Confidence: 200,
		Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional,
	}
	base.NumLinks = 1
	for _, tc := range []struct {
		name string
		edit func(*controller.Node)
		want coord.HealKind
	}{
		{"measured quiet weak link", nil, coord.HealRelocate},
		{"one-sided link", func(n *controller.Node) { n.Links[0].Flags &^= wmproto.LinkBidirectional }, coord.HealReformBackhaul},
		{"approximate link", func(n *controller.Node) { n.Links[0].Flags |= wmproto.LinkApprox }, coord.HealReformBackhaul},
		{"low confidence link", func(n *controller.Node) { n.Links[0].Confidence = 32 }, coord.HealReformBackhaul},
		{"telemetry stale", func(n *controller.Node) { n.TelemetryStale = true }, coord.HealRejoin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := base
			if tc.edit != nil {
				tc.edit(&n)
			}
			p := planFor([]controller.Node{n})
			if len(p.Heals) != 1 || p.Heals[0].Kind != tc.want {
				t.Fatalf("heals=%+v, want %v", p.Heals, tc.want)
			}
			if tc.name == "telemetry stale" && len(p.Channels) != 0 {
				t.Fatalf("stale radio generated channel plan: %+v", p.Channels)
			}
		})
	}
}
