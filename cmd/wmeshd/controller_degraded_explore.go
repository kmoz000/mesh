package main

import (
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// degradedExplorationChoices replaces the hop-cost proposal for a child only
// when its current link is freshly degraded and its local trial-readiness
// names one exact, eligible alternate BSSID. A scan cannot estimate service
// goodput: the later guarded trial must measure both directions and roll back
// a regression. NextParentSwitch still checks the applied rootward tree.
func degradedExplorationChoices(choices []coord.ParentChoice,
	nodes map[wmproto.NodeID]controller.Node,
	applied map[wmproto.NodeID]coord.AppliedParent,
	owners map[[6]byte]ownedPathAP, candidates []coord.PathEdge,
	now time.Time, maxAge time.Duration) []coord.ParentChoice {
	out := append([]coord.ParentChoice(nil), choices...)
	for id, child := range nodes {
		current, haveCurrent := applied[id]
		r := child.PathTelemetry.TrialReadiness
		if !haveCurrent || !current.Verified || !r.Present || !r.ServiceMeasureReady ||
			child.NumRadios < 0 || child.NumRadios > len(child.Radios) ||
			child.NumLinks < 0 || child.NumLinks > len(child.Links) ||
			child.PathTelemetry.NumCandidates < 0 ||
			child.PathTelemetry.NumCandidates > len(child.PathTelemetry.Candidates) ||
			!freshPathEvidenceAt(now, maxAge, current.SeenAt) {
			continue
		}
		from, ok := currentChildLink(child, current.Parent, owners)
		if !ok || from != r.CurrentBSSID {
			continue
		}
		owner, ok := owners[r.TargetBSSID]
		if !ok || owner.ambiguous || owner.node == id || owner.node == current.Parent {
			continue
		}
		var link wmproto.LinkRecord
		linkCount := 0
		for i := 0; i < child.NumLinks; i++ {
			if child.Links[i].Peer == from && child.Links[i].Flags&wmproto.LinkBackhaul != 0 {
				link, linkCount = child.Links[i], linkCount+1
			}
		}
		if linkCount != 1 {
			continue
		}
		var target pathtelemetry.Candidate
		matches := 0
		for i := 0; i < child.PathTelemetry.NumCandidates; i++ {
			c := child.PathTelemetry.Candidates[i]
			if c.BSSID == r.TargetBSSID && c.Radio == r.Radio &&
				c.FrequencyMHz == r.FrequencyMHz {
				target, matches = c, matches+1
			}
		}
		if matches != 1 || !coord.AdmitDegradedTrial(now, child.LastReport,
			maxAge, link, target) {
			continue
		}
		edge, eligible := coord.EligibleCandidatePath(now, maxAge,
			coord.CandidatePathEvidence{Child: id, Parent: owner.node,
				ChildRadios: child.Radios[:child.NumRadios], ParentRadios: owner.radios,
				ChildReportAt: child.LastReport, ParentReportAt: owner.at,
				ParentAP: owner.ap, ParentAPAt: owner.at,
				Candidate: target, CandidateReportAt: child.LastReport, Verified: true})
		if !eligible || !candidatePairPresent(id, owner.node, candidates) {
			continue
		}
		choice := coord.ParentChoice{Node: id, Parent: owner.node,
			Cost: uint64(edge.Cost), Changed: true, Reason: "degraded_trial"}
		replaced := false
		for i := range out {
			if out[i].Node == id {
				out[i], replaced = choice, true
				break
			}
		}
		if !replaced {
			out = append(out, choice)
		}
	}
	return out
}

func candidatePairPresent(child, parent wmproto.NodeID, edges []coord.PathEdge) bool {
	for _, edge := range edges {
		if edge.From == child && edge.To == parent && edge.Verified && edge.Cost > 0 {
			return true
		}
	}
	return false
}
