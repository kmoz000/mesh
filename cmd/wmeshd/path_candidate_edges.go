package main

import (
	"sort"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// pathReportExtras must be captured from the same authenticated Report as the
// controller Node snapshot. Boot and Sequence prevent mixing old AP ownership
// or scan observations with newer radio state. Candidates never imply owner.
type pathReportExtras struct {
	Node          wmproto.NodeID
	Boot          wmproto.BootID
	Sequence      uint64
	Extras        pathtelemetry.Extras
	Authenticated bool
}

// trustedRootPathAPs contains local AP readback, not inferred identities from
// an Ethernet address, NodeID, or a remote scan candidate.
type trustedRootPathAPs struct {
	Radios     []wmproto.RadioRecord
	APBSS      []pathtelemetry.APBSS
	ObservedAt time.Time
	Verified   bool
}

type ownedPathAP struct {
	node      wmproto.NodeID
	ap        pathtelemetry.APBSS
	at        time.Time
	radios    []wmproto.RadioRecord
	ambiguous bool
}

// pathCandidateEdgesFromReports produces advisory candidate edges for the
// opt-in planner. The caller must provide authenticated extras bound to exact
// controller snapshots; this function never actuates or proves forwarding.
func pathCandidateEdgesFromReports(root wmproto.NodeID, local trustedRootPathAPs,
	nodes []controller.Node, reports []pathReportExtras, now time.Time, maxAge time.Duration) []coord.PathEdge {
	if root == (wmproto.NodeID{}) || now.IsZero() || maxAge <= 0 {
		return nil
	}

	nodeByID := make(map[wmproto.NodeID]controller.Node, len(nodes))
	duplicateNode := make(map[wmproto.NodeID]bool)
	for _, n := range nodes {
		if n.ID == root || !freshPathReport(n, now, maxAge) ||
			n.Boot == (wmproto.BootID{}) || n.Sequence == 0 ||
			n.NumRadios < 0 || n.NumRadios > len(n.Radios) {
			continue
		}
		if _, exists := nodeByID[n.ID]; exists {
			duplicateNode[n.ID] = true
		}
		nodeByID[n.ID] = n
	}

	extraByID := make(map[wmproto.NodeID]pathtelemetry.Extras, len(reports))
	duplicateExtra := make(map[wmproto.NodeID]bool)
	for _, r := range reports {
		n, ok := nodeByID[r.Node]
		if !ok || !r.Authenticated || r.Boot != n.Boot || r.Sequence != n.Sequence {
			continue
		}
		if _, exists := extraByID[r.Node]; exists {
			duplicateExtra[r.Node] = true
		}
		extraByID[r.Node] = r.Extras
	}
	for id := range duplicateNode {
		delete(nodeByID, id)
		delete(extraByID, id)
	}
	for id := range duplicateExtra {
		delete(extraByID, id)
	}

	owners := make(map[[6]byte]ownedPathAP)
	addOwner := func(id wmproto.NodeID, ap pathtelemetry.APBSS, at time.Time, radios []wmproto.RadioRecord) {
		if !validPathMAC(ap.BSSID) {
			return
		}
		if old, exists := owners[ap.BSSID]; exists {
			old.ambiguous = true
			owners[ap.BSSID] = old
			return
		}
		owners[ap.BSSID] = ownedPathAP{node: id, ap: ap, at: at, radios: radios}
	}
	if local.Verified && freshPathEvidenceAt(now, maxAge, local.ObservedAt) {
		for _, ap := range local.APBSS {
			addOwner(root, ap, local.ObservedAt, local.Radios)
		}
	}
	for id, n := range nodeByID {
		extras, ok := extraByID[id]
		if !ok || extras.NumAPBSS < 0 || extras.NumAPBSS > len(extras.APBSS) {
			continue
		}
		for i := 0; i < extras.NumAPBSS; i++ {
			addOwner(id, extras.APBSS[i], n.LastReport, n.Radios[:n.NumRadios])
		}
	}

	seen := make(map[[2]wmproto.NodeID]bool)
	var edges []coord.PathEdge
	for id, n := range nodeByID {
		extras, ok := extraByID[id]
		if !ok || extras.NumCandidates < 0 || extras.NumCandidates > len(extras.Candidates) {
			continue
		}
		for i := 0; i < extras.NumCandidates; i++ {
			c := extras.Candidates[i]
			owner, ok := owners[c.BSSID]
			if !ok || owner.ambiguous || owner.node == id {
				continue
			}
			pair := [2]wmproto.NodeID{id, owner.node}
			if seen[pair] {
				continue
			}
			edge, ok := coord.EligibleCandidatePath(now, maxAge, coord.CandidatePathEvidence{
				Child: id, Parent: owner.node,
				ChildRadios: n.Radios[:n.NumRadios], ParentRadios: owner.radios,
				ChildReportAt: n.LastReport, ParentReportAt: owner.at,
				ParentAP: owner.ap, ParentAPAt: owner.at,
				Candidate: c, CandidateReportAt: n.LastReport, Verified: true,
			})
			if !ok {
				continue
			}
			seen[pair] = true
			edges = append(edges, edge)
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return pathIDLess(edges[i].From, edges[j].From)
		}
		return pathIDLess(edges[i].To, edges[j].To)
	})
	return edges
}

func freshPathEvidenceAt(now time.Time, maxAge time.Duration, at time.Time) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= maxAge
}
