package sim

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

// The protocol graph is exercised with the same 8- and 35-second fault
// windows used by the release gate. It proves full-snapshot edge removal and
// alternate-parent visibility, not radio association or packet forwarding.
func TestAlternateParentGraphAcrossFaultWindows(t *testing.T) {
	for _, seconds := range []int{8, 35} {
		t.Run((time.Duration(seconds) * time.Second).String(), func(t *testing.T) {
			const trials = 10
			for trial := 0; trial < trials; trial++ {
				s := NewSim(int64(20261128 + seconds*100 + trial))
				build(s, 4, diamondNeighbors())
				ids := s.IDs()
				if out := s.PollAll(epoch); len(out) != 4 {
					t.Fatalf("trial %d: baseline reports=%d", trial, len(out))
				}
				// Parent 1 and leaf 3 stop observing each other. Parent 2
				// remains linked to leaf 3 and controller 0.
				s.nodes[ids[1]].peers = []wmproto.NodeID{ids[0]}
				s.nodes[ids[3]].peers = []wmproto.NodeID{ids[2]}
				for tick := 1; tick <= seconds; tick++ {
					out := s.PollAll(epoch.Add(time.Duration(tick) * time.Second))
					assertOneAcceptEach(t, out, ids)
					if s.Graph.HasEdge(ids[1], ids[3]) || s.Graph.HasEdge(ids[3], ids[1]) {
						t.Fatalf("trial %d tick %d: stale parent link retained", trial, tick)
					}
					if !s.Graph.HasEdge(ids[3], ids[2]) || !s.Graph.HasEdge(ids[2], ids[3]) || !s.Graph.HasEdge(ids[2], ids[0]) {
						t.Fatalf("trial %d tick %d: alternate-parent graph missing", trial, tick)
					}
				}
				// Restore the original radio graph; the next full snapshot
				// must recover both parent edges without a stale duplicate.
				s.nodes[ids[1]].peers = []wmproto.NodeID{ids[0], ids[3]}
				s.nodes[ids[3]].peers = []wmproto.NodeID{ids[1], ids[2]}
				out := s.PollAll(epoch.Add(time.Duration(seconds+1) * time.Second))
				assertOneAcceptEach(t, out, ids)
				if !s.Graph.HasEdge(ids[1], ids[3]) || !s.Graph.HasEdge(ids[3], ids[1]) || s.Graph.EdgeCount() != 8 {
					t.Fatalf("trial %d: restored graph mismatch, edges=%d", trial, s.Graph.EdgeCount())
				}
			}
			t.Logf("simulated_fault_seconds=%d trials=%d graph_snapshots=%d", seconds, trials, trials*(seconds+2))
		})
	}
}
