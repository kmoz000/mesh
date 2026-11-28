package coord

import (
	"math/rand"
	"reflect"
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

var pathEpoch = time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)

func edge(from, to byte, cost uint32, seen time.Time) PathEdge {
	return PathEdge{From: node(from), To: node(to), Cost: cost, SeenAt: seen, Verified: true}
}

func chosen(choices []ParentChoice, id byte) (ParentChoice, bool) {
	for _, choice := range choices {
		if choice.Node == node(id) {
			return choice, true
		}
	}
	return ParentChoice{}, false
}

func assertTree(t *testing.T, root wmproto.NodeID, choices []ParentChoice) {
	t.Helper()
	parent := make(map[wmproto.NodeID]wmproto.NodeID)
	for _, choice := range choices {
		if choice.Node == root || choice.Parent == (wmproto.NodeID{}) {
			t.Fatalf("invalid choice: %+v", choice)
		}
		parent[choice.Node] = choice.Parent
	}
	for _, choice := range choices {
		seen := make(map[wmproto.NodeID]bool)
		for at := choice.Node; at != root; at = parent[at] {
			if at == (wmproto.NodeID{}) || seen[at] {
				t.Fatalf("choice for %x does not reach root: %+v", choice.Node, choices)
			}
			seen[at] = true
		}
	}
}

func TestPlanParentsMetricChangeAndDeterministicTie(t *testing.T) {
	edges := []PathEdge{
		edge(2, 1, 10, pathEpoch), edge(3, 1, 11, pathEpoch),
		edge(4, 2, 5, pathEpoch), edge(4, 3, 6, pathEpoch),
	}
	policy := ParentPolicy{MaxAge: 3 * time.Second}
	got := PlanParents(node(1), pathEpoch, edges, nil, policy)
	assertTree(t, node(1), got)
	if c, _ := chosen(got, 4); c.Parent != node(2) || c.Cost != 15 {
		t.Fatalf("expected lowest additive path through node 2: %+v", got)
	}
	for i := range edges {
		if edges[i].From == node(4) && edges[i].To == node(2) {
			edges[i].Cost = 20
		}
	}
	got = PlanParents(node(1), pathEpoch, edges, nil, policy)
	if c, _ := chosen(got, 4); c.Parent != node(3) || c.Cost != 17 {
		t.Fatalf("metric change should choose node 3: %+v", got)
	}
	// Equal-cost paths choose the lower parent ID, regardless of report order.
	edges[2].Cost = 7 // 7 + 10 == 6 + 11
	want := PlanParents(node(1), pathEpoch, edges, nil, policy)
	if c, _ := chosen(want, 4); c.Parent != node(2) || c.Cost != 17 {
		t.Fatalf("equal-cost tie did not choose lower parent: %+v", want)
	}
	for seed := int64(0); seed < 50; seed++ {
		copyEdges := append([]PathEdge(nil), edges...)
		rand.New(rand.NewSource(seed)).Shuffle(len(copyEdges), func(i, j int) {
			copyEdges[i], copyEdges[j] = copyEdges[j], copyEdges[i]
		})
		got := PlanParents(node(1), pathEpoch, copyEdges, nil, policy)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d changed deterministic plan: got %+v want %+v", seed, got, want)
		}
	}
}

func TestPlanParentsFailsClosedOnStaleAndUnverifiedPaths(t *testing.T) {
	now := pathEpoch.Add(5 * time.Second)
	policy := ParentPolicy{MaxAge: 2 * time.Second}
	edges := []PathEdge{
		edge(2, 1, 10, now), edge(3, 1, 10, now),
		edge(4, 2, 1, now.Add(-3*time.Second)), // stale
		edge(4, 3, 2, now),
	}
	edges[3].Verified = false
	if _, ok := chosen(PlanParents(node(1), now, edges, nil, policy), 4); ok {
		t.Fatal("stale and unverified candidates must not produce a route")
	}
	edges[3].Verified = true
	got := PlanParents(node(1), now, edges, nil, policy)
	if c, ok := chosen(got, 4); !ok || c.Parent != node(3) {
		t.Fatalf("fresh verified alternate missing: %+v", got)
	}
	edges[1].SeenAt = now.Add(-3 * time.Second) // alternate parent loses root path
	if _, ok := chosen(PlanParents(node(1), now, edges, nil, policy), 4); ok {
		t.Fatal("parent with stale root path must not be selected")
	}
	if got := PlanParents(node(1), now, edges, nil, ParentPolicy{}); len(got) != 0 {
		t.Fatalf("missing freshness policy should fail closed: %+v", got)
	}
}

func TestPlanParentsPartitionFlapHoldDownAndHysteresis(t *testing.T) {
	policy := ParentPolicy{MaxAge: 3 * time.Second, MinGain: 3, HoldDown: 10 * time.Second}
	base := []PathEdge{
		edge(2, 1, 10, pathEpoch), edge(3, 1, 12, pathEpoch),
		edge(4, 2, 5, pathEpoch), edge(4, 3, 6, pathEpoch),
	}
	current := map[wmproto.NodeID]ParentState{node(4): {Parent: node(2), SwitchedAt: pathEpoch}}
	// The primary parent partitions. Its remaining child edge is not enough
	// without a verified path onward to the root. Emergency failover bypasses
	// hold-down immediately.
	partition := append([]PathEdge(nil), base[1:]...)
	got := PlanParents(node(1), pathEpoch.Add(time.Second), partition, current, policy)
	assertTree(t, node(1), got)
	if c, ok := chosen(got, 4); !ok || c.Parent != node(3) || c.Cost != 18 {
		t.Fatalf("partition should use alternate parent: %+v", got)
	}
	// The primary reappears but the applied alternate remains during hold-down.
	for i := range base {
		base[i].SeenAt = pathEpoch.Add(2 * time.Second)
	}
	current[node(4)] = ParentState{Parent: node(3), SwitchedAt: pathEpoch.Add(time.Second)}
	got = PlanParents(node(1), pathEpoch.Add(2*time.Second), base, current, policy)
	if c, _ := chosen(got, 4); c.Parent != node(3) || c.Reason != "hold_down" {
		t.Fatalf("brief recovery should not flap: %+v", got)
	}
	// After hold-down, an improvement smaller than MinGain is still ignored.
	base[2].Cost = 8 // path via 2 costs 18, equal to path via 3
	for i := range base {
		base[i].SeenAt = pathEpoch.Add(12 * time.Second)
	}
	got = PlanParents(node(1), pathEpoch.Add(12*time.Second), base, current, policy)
	if c, _ := chosen(got, 4); c.Parent != node(3) || c.Reason != "hysteresis" {
		t.Fatalf("small metric movement should not flap: %+v", got)
	}
	// A sustained gain past the threshold permits a new proposal.
	base[2].Cost = 4
	got = PlanParents(node(1), pathEpoch.Add(12*time.Second), base, current, policy)
	if c, _ := chosen(got, 4); c.Parent != node(2) || c.Cost != 14 || !c.Changed {
		t.Fatalf("strong fresh improvement should switch: %+v", got)
	}
}

func TestPlanParentsBreaksRetainedCycle(t *testing.T) {
	edges := []PathEdge{
		edge(2, 1, 5, pathEpoch), edge(3, 1, 6, pathEpoch),
		edge(2, 3, 1, pathEpoch), edge(3, 2, 1, pathEpoch),
	}
	current := map[wmproto.NodeID]ParentState{
		node(2): {Parent: node(3), SwitchedAt: pathEpoch},
		node(3): {Parent: node(2), SwitchedAt: pathEpoch},
	}
	got := PlanParents(node(1), pathEpoch.Add(time.Second), edges, current,
		ParentPolicy{MaxAge: 2 * time.Second, HoldDown: time.Minute})
	assertTree(t, node(1), got)
	if c, _ := chosen(got, 2); c.Parent != node(1) || c.Reason != "cycle_break" {
		t.Fatalf("lowest-distance member should break retained cycle: %+v", got)
	}
	if c, _ := chosen(got, 3); c.Parent != node(2) || c.Cost != 6 {
		t.Fatalf("other member should retain valid path through root-bound node: %+v", got)
	}
}

func TestPlanParentsSeededAdverseSnapshots(t *testing.T) {
	const size = 24
	policy := ParentPolicy{MaxAge: 2 * time.Second, MinGain: 4, HoldDown: 5 * time.Second}
	now := pathEpoch.Add(10 * time.Second)
	for seed := int64(0); seed < 100; seed++ {
		rng := rand.New(rand.NewSource(seed + 20261128))
		var edges []PathEdge
		for from := byte(2); from <= size; from++ {
			for to := byte(1); to <= size; to++ {
				if from == to || rng.Intn(5) != 0 {
					continue
				}
				e := edge(from, to, uint32(1+rng.Intn(25)), now)
				switch rng.Intn(9) {
				case 0:
					e.Verified = false
				case 1:
					e.SeenAt = now.Add(-3 * time.Second)
				case 2:
					e.SeenAt = now.Add(time.Second)
				}
				edges = append(edges, e)
			}
		}
		current := make(map[wmproto.NodeID]ParentState)
		for id := byte(2); id <= size; id++ {
			current[node(id)] = ParentState{Parent: node(byte(1 + rng.Intn(size))), SwitchedAt: now.Add(-time.Second)}
		}
		got := PlanParents(node(1), now, edges, current, policy)
		assertTree(t, node(1), got)
		// An independent reachability closure verifies both completeness and
		// that every proposed arc is still fresh and verified.
		reachable := map[wmproto.NodeID]bool{node(1): true}
		for i := 0; i < size; i++ {
			for _, e := range edges {
				if e.Verified && !e.SeenAt.After(now) && now.Sub(e.SeenAt) <= policy.MaxAge && reachable[e.To] {
					reachable[e.From] = true
				}
			}
		}
		if len(got) != len(reachable)-1 {
			t.Fatalf("seed %d: choices=%d reachable=%d", seed, len(got), len(reachable)-1)
		}
		for _, c := range got {
			valid := false
			for _, e := range edges {
				if e.From == c.Node && e.To == c.Parent && e.Verified &&
					!e.SeenAt.After(now) && now.Sub(e.SeenAt) <= policy.MaxAge {
					valid = true
					break
				}
			}
			if !valid {
				t.Fatalf("seed %d: chosen unverified/stale edge %+v", seed, c)
			}
		}
	}
}

func TestPlanParentsMaxAgentChain(t *testing.T) {
	const count = 128
	var edges []PathEdge
	for id := byte(2); id <= count; id++ {
		edges = append(edges, edge(id, id-1, 1, pathEpoch))
		edges = append(edges, edge(id, 1, 1000, pathEpoch))
	}
	got := PlanParents(node(1), pathEpoch, edges, nil, ParentPolicy{MaxAge: time.Second})
	assertTree(t, node(1), got)
	if len(got) != count-1 {
		t.Fatalf("got %d parent choices for %d agents", len(got), count)
	}
	if c, _ := chosen(got, count); c.Parent != node(count-1) || c.Cost != count-1 {
		t.Fatalf("longest chain path wrong: %+v", c)
	}
}

func BenchmarkPlanParents128Nodes(b *testing.B) {
	var edges []PathEdge
	for id := byte(2); id <= 128; id++ {
		edges = append(edges, edge(id, id-1, 1, pathEpoch), edge(id, 1, 1000, pathEpoch))
	}
	policy := ParentPolicy{MaxAge: time.Second, MinGain: 3, HoldDown: 5 * time.Second}
	current := make(map[wmproto.NodeID]ParentState)
	for id := byte(2); id <= 128; id++ {
		current[node(id)] = ParentState{Parent: node(id - 1), SwitchedAt: pathEpoch}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(PlanParents(node(1), pathEpoch, edges, current, policy)) != 127 {
			b.Fatal("incomplete benchmark plan")
		}
	}
}
