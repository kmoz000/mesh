package coord

import (
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func advisoryEdge(from, to byte, e AdvisoryLinkEvidence) AdvisoryPathEdge {
	return AdvisoryPathEdge{PathEdge: edge(from, to, 1, pathEpoch), Evidence: e}
}

func TestAdvisoryCostUsesObservedWidthAndUnknownPenalty(t *testing.T) {
	for _, width := range []uint16{20, 40, 80, 160, 320} {
		cost := AdvisoryPathCost(AdvisoryLinkEvidence{SignalDBm: -55, WidthMHz: width, TXRate100K: 20000})
		if width == 20 && cost != 1320 {
			t.Fatalf("20 MHz cost = %d", cost)
		}
		if width == 320 && cost != 1000 {
			t.Fatalf("320 MHz cost = %d", cost)
		}
	}
	good := AdvisoryLinkEvidence{SignalDBm: -55, WidthMHz: 80, TXRate100K: 20000}
	unknown := good
	unknown.SignalDBm, unknown.TXRate100K = 0, 0
	if AdvisoryPathCost(unknown) <= AdvisoryPathCost(good) {
		t.Fatal("missing measurements ranked as a perfect link")
	}
	noisy := good
	noisy.SignalDBm, noisy.NoiseDBm = -72, -88
	if AdvisoryPathCost(noisy) <= AdvisoryPathCost(good) {
		t.Fatal("weak signal and low SNR did not increase cost")
	}
}

func TestAdvisoryEvidenceUsesCapabilityWithoutInventingCapacity(t *testing.T) {
	for _, width := range []uint16{20, 80, 160, 320} {
		candidate := CandidateLinkEvidence(pathtelemetry.Candidate{SignalDBm: -50},
			wmproto.RadioRecord{Width: width}, wmproto.RadioRecord{Width: 320})
		if candidate.WidthMHz != width || candidate.TXRate100K != 0 {
			t.Fatalf("invented candidate capacity at %d MHz: %+v", width, candidate)
		}
	}
	current := CurrentLinkEvidence(wmproto.LinkRecord{RSSI: -61, NoiseDBm: -90,
		TXRate: 18000, RetryPermil: 21}, wmproto.RadioRecord{Width: 80})
	if current.WidthMHz != 80 || current.TXRate100K != 18000 || current.RetryPermil != 21 {
		t.Fatalf("lost measured current-link data: %+v", current)
	}
}

func TestAdvisoryPlannerDiffersFromHopCountButCannotIssueUnmeasuredUpgrade(t *testing.T) {
	strong := AdvisoryLinkEvidence{SignalDBm: -50, WidthMHz: 160, TXRate100K: 20000}
	weak := AdvisoryLinkEvidence{SignalDBm: -95, WidthMHz: 20, TXRate100K: 500, RetryPermil: 255}
	unknownTarget := AdvisoryLinkEvidence{SignalDBm: -50, WidthMHz: 160}
	edges := []AdvisoryPathEdge{
		advisoryEdge(2, 1, weak), advisoryEdge(2, 3, unknownTarget), advisoryEdge(3, 1, strong),
	}
	old := map[wmproto.NodeID]ParentState{node(2): {Parent: node(1)}}
	hops := PlanParents(node(1), pathEpoch, []PathEdge{
		edge(2, 1, 1, pathEpoch), edge(2, 3, 1, pathEpoch), edge(3, 1, 1, pathEpoch),
	}, old, ParentPolicy{MaxAge: 3 * time.Second})
	if c, _ := chosen(hops, 2); c.Parent != node(1) {
		t.Fatalf("hop-count baseline unexpectedly changed parent: %+v", c)
	}
	choices := PlanAdvisoryParents(node(1), pathEpoch, edges, old, 3*time.Second, 0)
	assertTree(t, node(1), choices)
	if c, _ := chosen(choices, 2); c.Parent != node(3) {
		t.Fatalf("weighted advisory path did not avoid degraded direct edge: %+v", c)
	}
	t.Logf("simulation: hop-count parent=1, advisory parent=3; direct cost=%d, relay path cost=%d; target capacity measured=false",
		AdvisoryPathCost(weak), AdvisoryPathCost(unknownTarget)+AdvisoryPathCost(strong))
	if AdvisoryUpgradeMeasured(edges[0], edges[1], pathEpoch, 3*time.Second) {
		t.Fatal("scan-only target authorized a measured-capacity upgrade")
	}
	edges[1].Evidence.TXRate100K = 20000
	if !AdvisoryUpgradeMeasured(edges[0], edges[1], pathEpoch, 3*time.Second) {
		t.Fatal("two measured links rejected")
	}
	edges[1].SeenAt = pathEpoch.Add(-4 * time.Second)
	if AdvisoryUpgradeMeasured(edges[0], edges[1], pathEpoch, 3*time.Second) {
		t.Fatal("stale target rate authorized an upgrade")
	}
	edges[1].SeenAt, edges[1].Verified = pathEpoch, false
	if AdvisoryUpgradeMeasured(edges[0], edges[1], pathEpoch, 3*time.Second) {
		t.Fatal("unverified target rate authorized an upgrade")
	}
}

func TestAdvisoryPlannerHysteresisAndFreshness(t *testing.T) {
	strong := AdvisoryLinkEvidence{SignalDBm: -50, WidthMHz: 160, TXRate100K: 20000}
	almost := AdvisoryLinkEvidence{SignalDBm: -95, WidthMHz: 20, TXRate100K: 500}
	edges := []AdvisoryPathEdge{
		advisoryEdge(2, 1, almost), advisoryEdge(2, 3, strong), advisoryEdge(3, 1, strong),
	}
	old := map[wmproto.NodeID]ParentState{node(2): {Parent: node(1)}}
	choices := PlanAdvisoryParents(node(1), pathEpoch, edges, old, 3*time.Second, 0)
	if c, _ := chosen(choices, 2); c.Parent != node(1) || c.Reason != "hysteresis" {
		t.Fatalf("small gain caused churn: %+v", c)
	}
	edges[1].SeenAt = pathEpoch.Add(-4 * time.Second)
	choices = PlanAdvisoryParents(node(1), pathEpoch, edges, old, 3*time.Second, 0)
	if c, _ := chosen(choices, 2); c.Parent != node(1) {
		t.Fatalf("stale alternate chosen: %+v", c)
	}
}
