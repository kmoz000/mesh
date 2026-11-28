package coord

import (
	"sort"
	"time"

	"wantasticmesh/internal/wmproto"
)

// PathEdge is a directed, authenticated observation from a child toward a
// possible parent. Cost is a positive additive path cost in caller-defined
// units; all edges in one snapshot must use the same units and calibration.
type PathEdge struct {
	From, To wmproto.NodeID
	Cost     uint32
	SeenAt   time.Time
	Verified bool
}

// ParentState is the last applied parent, not merely the last proposal.
type ParentState struct {
	Parent     wmproto.NodeID
	SwitchedAt time.Time
}

type ParentPolicy struct {
	MaxAge   time.Duration
	MinGain  uint64 // minimum path-cost improvement required for a healthy move
	HoldDown time.Duration
}

// ParentChoice is a proposal only. A caller must independently verify that a
// radio can associate, that security matches, and that the control path to the
// chosen parent is still alive before changing the device configuration.
type ParentChoice struct {
	Node, Parent wmproto.NodeID
	Cost         uint64
	Changed      bool
	Reason       string
}

type pathArc struct {
	to   wmproto.NodeID
	cost uint32
}

// PlanParents chooses a root-reachable directed tree from one fresh snapshot.
// Stale, unverified, zero-cost and malformed edges are excluded. With no
// hysteresis the result is a minimum-additive-cost tree. A valid applied
// parent may be retained under hysteresis or hold-down, but a broken parent
// never blocks an alternate. Positive edge costs and a cycle-break pass keep
// simultaneous proposals loop-free. The result is sorted by node ID and has
// no entry for nodes without a verified path to root.
func PlanParents(root wmproto.NodeID, now time.Time, edges []PathEdge, current map[wmproto.NodeID]ParentState, policy ParentPolicy) []ParentChoice {
	if root == (wmproto.NodeID{}) || now.IsZero() || policy.MaxAge <= 0 {
		return nil
	}
	byFrom := make(map[wmproto.NodeID]map[wmproto.NodeID]uint32)
	nodeSet := map[wmproto.NodeID]bool{root: true}
	for _, e := range edges {
		if !e.Verified || e.Cost == 0 || e.From == (wmproto.NodeID{}) ||
			e.To == (wmproto.NodeID{}) || e.From == e.To || e.From == root ||
			e.SeenAt.IsZero() || e.SeenAt.After(now) || now.Sub(e.SeenAt) > policy.MaxAge {
			continue
		}
		if byFrom[e.From] == nil {
			byFrom[e.From] = make(map[wmproto.NodeID]uint32)
		}
		if old, ok := byFrom[e.From][e.To]; !ok || e.Cost < old {
			byFrom[e.From][e.To] = e.Cost
		}
		nodeSet[e.From], nodeSet[e.To] = true, true
	}
	nodes := make([]wmproto.NodeID, 0, len(nodeSet))
	for id := range nodeSet {
		nodes = append(nodes, id)
	}
	sort.Slice(nodes, func(i, j int) bool { return less(nodes[i], nodes[j]) })
	adj := make(map[wmproto.NodeID][]pathArc, len(byFrom))
	for from, neighbors := range byFrom {
		for to, cost := range neighbors {
			adj[from] = append(adj[from], pathArc{to, cost})
		}
		sort.Slice(adj[from], func(i, j int) bool { return less(adj[from][i].to, adj[from][j].to) })
	}

	// Bounded Bellman-Ford relaxation from the root over child-to-parent
	// edges. Each positive-cost best parent has strictly lower distance, so
	// the minimum-cost tree cannot contain a loop.
	dist := map[wmproto.NodeID]uint64{root: 0}
	best := make(map[wmproto.NodeID]wmproto.NodeID)
	for pass := 0; pass < len(nodes)-1; pass++ {
		changed := false
		for _, from := range nodes {
			if from == root {
				continue
			}
			for _, arc := range adj[from] {
				parentCost, ok := dist[arc.to]
				if !ok {
					continue
				}
				candidate := parentCost + uint64(arc.cost)
				old, known := dist[from]
				if !known || candidate < old || (candidate == old && less(arc.to, best[from])) {
					dist[from], best[from] = candidate, arc.to
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}

	selected := make(map[wmproto.NodeID]wmproto.NodeID, len(dist))
	reasons := make(map[wmproto.NodeID]string, len(dist))
	for _, id := range nodes {
		if id == root {
			continue
		}
		bestCost, reachable := dist[id]
		if !reachable {
			continue
		}
		selected[id], reasons[id] = best[id], "best_path"
		old, exists := current[id]
		if !exists || old.Parent == (wmproto.NodeID{}) || old.Parent == best[id] {
			continue
		}
		arcCost, edgeOK := byFrom[id][old.Parent]
		parentCost, parentOK := dist[old.Parent]
		if !edgeOK || !parentOK {
			continue
		}
		oldCost := parentCost + uint64(arcCost)
		inHoldDown := policy.HoldDown > 0 && !old.SwitchedAt.IsZero() &&
			!old.SwitchedAt.After(now) && now.Sub(old.SwitchedAt) < policy.HoldDown
		if inHoldDown {
			selected[id], reasons[id] = old.Parent, "hold_down"
		} else if oldCost-bestCost < policy.MinGain {
			selected[id], reasons[id] = old.Parent, "hysteresis"
		}
	}

	// Retaining multiple formerly valid parents can create a cycle when the
	// graph has changed. In each cycle, the member with the lowest optimal
	// distance must have an optimal parent outside that cycle.
	for {
		cycle := findParentCycle(nodes, root, selected)
		if len(cycle) == 0 {
			break
		}
		breakAt := cycle[0]
		for _, id := range cycle[1:] {
			if dist[id] < dist[breakAt] || (dist[id] == dist[breakAt] && less(id, breakAt)) {
				breakAt = id
			}
		}
		selected[breakAt], reasons[breakAt] = best[breakAt], "cycle_break"
	}

	out := make([]ParentChoice, 0, len(selected))
	actualCost := map[wmproto.NodeID]uint64{root: 0}
	for _, id := range nodes {
		parent, ok := selected[id]
		if !ok || parent == (wmproto.NodeID{}) {
			continue
		}
		var trail []wmproto.NodeID
		for at := id; ; at = selected[at] {
			if _, known := actualCost[at]; known {
				break
			}
			trail = append(trail, at)
		}
		for i := len(trail) - 1; i >= 0; i-- {
			at := trail[i]
			actualCost[at] = uint64(byFrom[at][selected[at]]) + actualCost[selected[at]]
		}
		out = append(out, ParentChoice{Node: id, Parent: parent, Cost: actualCost[id],
			Changed: current[id].Parent != parent, Reason: reasons[id]})
	}
	return out
}

func findParentCycle(nodes []wmproto.NodeID, root wmproto.NodeID, selected map[wmproto.NodeID]wmproto.NodeID) []wmproto.NodeID {
	state := make(map[wmproto.NodeID]uint8, len(selected))
	for _, start := range nodes {
		if start == root || selected[start] == (wmproto.NodeID{}) || state[start] != 0 {
			continue
		}
		index := make(map[wmproto.NodeID]int)
		var path []wmproto.NodeID
		for at := start; at != root; at = selected[at] {
			if at == (wmproto.NodeID{}) || state[at] == 2 {
				break
			}
			if state[at] == 1 {
				i := index[at]
				return path[i:]
			}
			state[at] = 1
			index[at] = len(path)
			path = append(path, at)
		}
		for _, at := range path {
			state[at] = 2
		}
	}
	return nil
}
