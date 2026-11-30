package coord

import (
	"sort"
	"time"

	"wantasticmesh/internal/wmproto"
)

// AppliedParent is the last independently observed parent relationship. A
// proposal is never treated as applied state. SeenAt qualifies the observation;
// SwitchedAt is the last confirmed change and controls normal-move hold-down.
type AppliedParent struct {
	Parent     wmproto.NodeID
	SeenAt     time.Time
	SwitchedAt time.Time
	Verified   bool
}

// PendingParentSwitch remains set until an independently observed outcome is
// reconciled. The scheduler never frees a timed-out slot automatically: a
// command or outcome could have been lost while the radio actually switched.
type PendingParentSwitch struct {
	ID       uint64
	Node     wmproto.NodeID
	From     wmproto.NodeID
	To       wmproto.NodeID
	IssuedAt time.Time
	Deadline time.Time
}

// ParentSwitchOutcome is an authenticated later report about the transaction.
// AppliedParent must also independently agree before the slot can be released.
type ParentSwitchOutcome struct {
	ID             uint64
	Node           wmproto.NodeID
	ObservedParent wmproto.NodeID
	SeenAt         time.Time
	Verified       bool
}

type SwitchSchedulePolicy struct {
	MaxAge           time.Duration
	HoldDown         time.Duration
	TrialTimeout     time.Duration
	RequireFewerHops bool // when the current path works, require an immediate hop-count gain
	ExploreDegraded  bool // opt-in: admit only a freshly observed degraded current link
}

type ScheduleStatus string

const (
	ScheduleReady              ScheduleStatus = "ready"
	ScheduleInvalidInput       ScheduleStatus = "invalid_input"
	ScheduleStaleProposal      ScheduleStatus = "stale_proposal"
	SchedulePending            ScheduleStatus = "pending"
	ScheduleReconcileRequired  ScheduleStatus = "reconcile_required"
	ScheduleNoEligibleProposal ScheduleStatus = "no_eligible_proposal"
)

// NextParentSwitch selects at most one transaction from a proposal snapshot.
// It uses the CURRENT applied tree, not the proposed tree, to test whether a
// target reaches the root without traversing the switching node. A stale or
// ambiguous current path fails closed. The caller still must verify BSSID,
// security, radio eligibility and forwarding before any device actuation.
func NextParentSwitch(root wmproto.NodeID, now, proposalAt time.Time, proposals []ParentChoice,
	candidates []PathEdge, applied map[wmproto.NodeID]AppliedParent, pending *PendingParentSwitch,
	nextID uint64, policy SwitchSchedulePolicy) (PendingParentSwitch, ScheduleStatus) {
	return NextEligibleParentSwitch(root, now, proposalAt, proposals, candidates, applied, pending, nextID, policy, nil)
}

// NextEligibleParentSwitch continues in deterministic node order when an
// otherwise loop-safe move lacks the caller's per-station execution evidence.
func NextEligibleParentSwitch(root wmproto.NodeID, now, proposalAt time.Time, proposals []ParentChoice,
	candidates []PathEdge, applied map[wmproto.NodeID]AppliedParent, pending *PendingParentSwitch,
	nextID uint64, policy SwitchSchedulePolicy, eligible func(PendingParentSwitch) bool) (PendingParentSwitch, ScheduleStatus) {
	if root == (wmproto.NodeID{}) || now.IsZero() || nextID == 0 ||
		policy.MaxAge <= 0 || policy.HoldDown < 0 ||
		policy.TrialTimeout <= 0 || policy.TrialTimeout > time.Minute {
		return PendingParentSwitch{}, ScheduleInvalidInput
	}
	if pending != nil {
		if pending.ID == 0 || pending.Node == (wmproto.NodeID{}) ||
			pending.From == (wmproto.NodeID{}) || pending.To == (wmproto.NodeID{}) ||
			pending.IssuedAt.IsZero() || pending.Deadline.IsZero() ||
			!pending.Deadline.After(pending.IssuedAt) {
			return PendingParentSwitch{}, ScheduleInvalidInput
		}
		if now.Before(pending.Deadline) {
			return PendingParentSwitch{}, SchedulePending
		}
		return PendingParentSwitch{}, ScheduleReconcileRequired
	}
	if proposalAt.IsZero() || proposalAt.After(now) || now.Sub(proposalAt) > policy.MaxAge {
		return PendingParentSwitch{}, ScheduleStaleProposal
	}
	order := append([]ParentChoice(nil), proposals...)
	sort.Slice(order, func(i, j int) bool { return less(order[i].Node, order[j].Node) })
	counts := make(map[wmproto.NodeID]int, len(order))
	for _, p := range order {
		counts[p.Node]++
	}
	for _, p := range order {
		if p.Node == (wmproto.NodeID{}) || p.Node == root ||
			p.Parent == (wmproto.NodeID{}) || p.Parent == p.Node || counts[p.Node] != 1 {
			continue
		}
		if !freshCandidateEdge(p.Node, p.Parent, candidates, now, policy.MaxAge) {
			continue
		}
		cur, ok := applied[p.Node]
		if !ok || !knownApplied(cur, now, policy.MaxAge) ||
			cur.Parent == p.Parent {
			continue
		}
		// A healthy current path must respect hold-down. If it is broken,
		// an eligible alternate can be tried immediately.
		currentHops, currentHealthy := appliedRootwardHops(p.Node, root, wmproto.NodeID{}, applied, now, policy.MaxAge)
		if currentHealthy && policy.HoldDown > 0 && !cur.SwitchedAt.IsZero() {
			if cur.SwitchedAt.After(now) || now.Sub(cur.SwitchedAt) < policy.HoldDown {
				continue
			}
		}
		parentHops, reachable := appliedRootwardHops(p.Parent, root, p.Node, applied, now, policy.MaxAge)
		if !reachable || (policy.RequireFewerHops && currentHealthy && parentHops+1 >= currentHops) {
			continue
		}
		intent := PendingParentSwitch{
			ID: nextID, Node: p.Node, From: cur.Parent, To: p.Parent,
			IssuedAt: now, Deadline: now.Add(policy.TrialTimeout),
		}
		if eligible == nil || eligible(intent) {
			return intent, ScheduleReady
		}
	}
	return PendingParentSwitch{}, ScheduleNoEligibleProposal
}

func freshCandidateEdge(from, to wmproto.NodeID, edges []PathEdge, now time.Time, maxAge time.Duration) bool {
	for _, e := range edges {
		if e.From == from && e.To == to && e.Verified && e.Cost > 0 &&
			!e.SeenAt.IsZero() && !e.SeenAt.After(now) && now.Sub(e.SeenAt) <= maxAge {
			return true
		}
	}
	return false
}

// ParentSwitchResolved releases a pending slot only when a fresh authenticated
// outcome and a separate applied-state observation agree on either the target
// or the original parent. Missing or late acknowledgments do not trigger a
// duplicate transaction. A failed trial that left the parent unknown requires
// reconciliation before another switch can be scheduled.
func ParentSwitchResolved(now time.Time, pending PendingParentSwitch,
	outcome ParentSwitchOutcome, applied map[wmproto.NodeID]AppliedParent,
	maxAge time.Duration) bool {
	if now.IsZero() || maxAge <= 0 || pending.ID == 0 ||
		pending.Node == (wmproto.NodeID{}) || pending.From == (wmproto.NodeID{}) ||
		pending.To == (wmproto.NodeID{}) || pending.IssuedAt.IsZero() ||
		pending.IssuedAt.After(now) ||
		outcome.ID != pending.ID || outcome.Node != pending.Node ||
		!outcome.Verified || outcome.SeenAt.IsZero() || outcome.SeenAt.After(now) ||
		!outcome.SeenAt.After(pending.IssuedAt) || now.Sub(outcome.SeenAt) > maxAge {
		return false
	}
	if outcome.ObservedParent != pending.From && outcome.ObservedParent != pending.To {
		return false
	}
	cur, ok := applied[pending.Node]
	return ok && freshApplied(cur, now, maxAge) &&
		cur.SeenAt.After(pending.IssuedAt) && cur.Parent == outcome.ObservedParent
}

func freshApplied(a AppliedParent, now time.Time, maxAge time.Duration) bool {
	return a.Verified && knownApplied(a, now, maxAge)
}

func knownApplied(a AppliedParent, now time.Time, maxAge time.Duration) bool {
	return a.Parent != (wmproto.NodeID{}) && !a.SeenAt.IsZero() &&
		!a.SeenAt.After(now) && now.Sub(a.SeenAt) <= maxAge
}

// appliedRootwardHops counts verified hops in the current tree. Reaching the
// switching node is equivalent to discovering a descendant target and fails.
// Cycles, missing parents and stale observations fail as well.
func appliedRootwardHops(start, root, forbidden wmproto.NodeID,
	applied map[wmproto.NodeID]AppliedParent, now time.Time, maxAge time.Duration) (int, bool) {
	if start == (wmproto.NodeID{}) {
		return 0, false
	}
	seen := make(map[wmproto.NodeID]bool)
	for at := start; at != root; {
		if at == forbidden || seen[at] {
			return 0, false
		}
		seen[at] = true
		state, ok := applied[at]
		if !ok || !freshApplied(state, now, maxAge) {
			return 0, false
		}
		at = state.Parent
	}
	return len(seen), true
}
