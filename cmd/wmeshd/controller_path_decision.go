package main

import (
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// parentSideReadback is supplied by a target AP, independently of the child
// whose STA will be changed. Its implementation must bind the child NodeID to
// the actual station MAC for later reconciliation. A nil source prevents all
// issuance. The agent separately validates its own current association.
type parentSideReadback interface {
	CanObserve(node, parent wmproto.NodeID, bssid [6]byte) bool
	Observe(node, parent wmproto.NodeID, bssid [6]byte, now time.Time) (observedAt time.Time, ok bool)
}

type pathIssueDecision struct {
	Node      wmproto.NodeID
	Boot      wmproto.BootID
	ReportSeq uint64
	FromBSSID [6]byte
	Directive wmproto.PathDirective
	Scheduled coord.PendingParentSwitch
}

// pathTrialControl is implemented by Controller. Keeping this boundary small
// lets the decision gate be exercised without a packet socket or RF device.
type pathTrialControl interface {
	ArmPathDirective(wmproto.NodeID, wmproto.BootID, uint64, [6]byte, wmproto.PathDirective, time.Time) error
	PendingPathTrial(wmproto.NodeID) (controller.PathTrial, bool)
	ResolvePathDirective(wmproto.NodeID, [6]byte, time.Time, time.Time) error
	HasPendingPathTrial() bool
	ExpireUnissuedPathDirective(wmproto.NodeID, wmproto.BootID, uint64, time.Time) bool
}

// controllerPathActor serializes all automatic parent transactions. A lost
// command, outcome, or proof leaves the pending slot occupied; timeout alone
// never permits another switch. The runtime must explicitly construct it with
// a parent-side readback source after enabling v3 and the experimental gate.
type controllerPathActor struct {
	root            wmproto.NodeID
	control         pathTrialControl
	proof           parentSideReadback
	policy          coord.SwitchSchedulePolicy
	nextID          uint64
	lastAttempt     map[wmproto.NodeID]time.Time
	pending         *pathIssueDecision
	remoteChallenge *remoteParentChallenge
}

func newControllerPathActor(root wmproto.NodeID, c pathTrialControl,
	proof parentSideReadback, policy coord.SwitchSchedulePolicy) *controllerPathActor {
	if root == (wmproto.NodeID{}) || c == nil || proof == nil ||
		policy.MaxAge <= 0 || policy.TrialTimeout <= 0 ||
		policy.TrialTimeout > time.Duration(wmproto.MaxPathTrialSeconds)*time.Second {
		return nil
	}
	return &controllerPathActor{root: root, control: c, proof: proof,
		policy: policy, nextID: 1, lastAttempt: make(map[wmproto.NodeID]time.Time)}
}

// Tick may be called at the normal controller cadence. The caller supplies
// current trusted root AP and authenticated node snapshots. Resolution uses a
// separate parent-side station observation, never the child's outcome alone.
func (a *controllerPathActor) Tick(local trustedRootPathAPs, nodes []controller.Node,
	applied map[wmproto.NodeID]coord.AppliedParent, now time.Time) coord.ScheduleStatus {
	if a == nil || now.IsZero() {
		return coord.ScheduleInvalidInput
	}
	if remote, ok := a.proof.(postOutcomeParentProof); ok {
		remote.RefreshParents(nodes, now)
	}
	if a.pending != nil {
		p := a.pending
		trial, active := a.control.PendingPathTrial(p.Node)
		if !active || trial.Directive != p.Directive || trial.AgentBoot != p.Boot {
			return coord.ScheduleReconcileRequired
		}
		if trial.FirstIssuedAt.IsZero() && a.control.ExpireUnissuedPathDirective(p.Node, p.Boot, p.Directive.ID, now) {
			a.pending = nil
			return coord.ScheduleNoEligibleProposal
		}
		if trial.Outcome.Status == wmproto.PathOutcomeAccepted ||
			trial.Outcome == (wmproto.PathOutcome{}) {
			if now.After(p.Scheduled.Deadline) {
				return coord.ScheduleReconcileRequired
			}
			return coord.SchedulePending
		}
		if trial.Outcome.ID != p.Directive.ID ||
			(trial.Outcome.Status != wmproto.PathOutcomeApplied &&
				trial.Outcome.Status != wmproto.PathOutcomeRolledBack &&
				trial.Outcome.Status != wmproto.PathOutcomeRejected) {
			return coord.ScheduleReconcileRequired
		}
		parent, bssid := p.Scheduled.From, p.FromBSSID
		if trial.Outcome.Status == wmproto.PathOutcomeApplied {
			parent, bssid = p.Scheduled.To, p.Directive.TargetBSSID
		}
		var observedAt time.Time
		var ok bool
		if parent == a.root {
			if a.remoteChallenge != nil {
				return coord.ScheduleReconcileRequired
			}
			observedAt, ok = a.proof.Observe(p.Node, parent, bssid, now)
		} else {
			remote, capable := a.proof.(postOutcomeParentProof)
			if !capable {
				return coord.ScheduleReconcileRequired
			}
			deadline := trial.OutcomeAt.Add(remoteProofWindow)
			after := trial.OutcomeAt
			if !now.After(after) {
				return coord.SchedulePending
			}
			if previous := a.remoteChallenge; previous != nil {
				if previous.child != p.Node || previous.parent != parent ||
					previous.bssid != bssid || !previous.outcomeAt.Equal(trial.OutcomeAt) {
					return coord.ScheduleReconcileRequired
				}
				after = previous.issuedAt
				deadline = after.Add(remoteProofWindow)
				observedAt, ok = remote.ObserveChallenge(*previous, now)
				if !ok && !now.After(deadline) {
					return coord.SchedulePending
				}
			}
			if !ok {
				if now.After(deadline) && !remote.CanRecheck(p.Node, parent, bssid, trial, after) {
					return coord.ScheduleReconcileRequired
				}
				challenge, started := remote.StartChallenge(p.Node, parent, bssid, trial.OutcomeAt, now)
				if !started {
					return coord.ScheduleReconcileRequired
				}
				a.remoteChallenge = &challenge
				return coord.SchedulePending
			}
		}
		resolveNow := now
		// The parent-side hostapd read occurs after the tick timestamp. Use
		// that later instant for Controller.ResolvePathDirective, but refuse
		// a clock jump or an observation from a different scheduling period.
		if observedAt.After(resolveNow) {
			if observedAt.Sub(resolveNow) > time.Second {
				return coord.ScheduleReconcileRequired
			}
			resolveNow = observedAt
		}
		if !ok || !freshPathEvidenceAt(resolveNow, a.policy.MaxAge, observedAt) ||
			!observedAt.After(trial.FirstIssuedAt) ||
			!observedAt.After(trial.OutcomeAt) ||
			a.control.ResolvePathDirective(p.Node, bssid, observedAt, resolveNow) != nil {
			return coord.ScheduleReconcileRequired
		}
		if a.remoteChallenge != nil {
			a.proof.(postOutcomeParentProof).ClearChallenge(*a.remoteChallenge)
			a.remoteChallenge = nil
		}
		a.pending = nil
		return coord.ScheduleReady
	}
	// A recreated actor must not issue a second command while its controller
	// still owns a transaction from the previous actor instance.
	if a.control.HasPendingPathTrial() {
		return coord.ScheduleReconcileRequired
	}
	decision, status := choosePathDirective(a.root, local, nodes, applied,
		a.proof, now, a.nextID, a.policy, a.lastAttempt)
	if status != coord.ScheduleReady {
		return status
	}
	if err := a.control.ArmPathDirective(decision.Node, decision.Boot,
		decision.ReportSeq, decision.FromBSSID, decision.Directive, now); err != nil {
		return coord.ScheduleNoEligibleProposal
	}
	a.pending = &decision
	a.lastAttempt[decision.Node] = now
	a.nextID++
	return coord.ScheduleReady
}

// choosePathDirective is the fail-closed deterministic controller decision.
// It consumes a single immutable snapshot and emits at most one proposal. It
// neither calls hostapd nor actuates a radio. The caller must opt in, then
// pass its result to Controller.ArmPathDirective against the same report boot
// and sequence. No capability is inferred from Wi-Fi generation, radio count,
// channel width or MLO presence; EligibleCandidatePath verifies the reported
// operating state and security of each exact BSSID.
func choosePathDirective(root wmproto.NodeID, local trustedRootPathAPs,
	nodes []controller.Node, applied map[wmproto.NodeID]coord.AppliedParent,
	proof parentSideReadback, now time.Time, nextID uint64,
	policy coord.SwitchSchedulePolicy, lastAttempt map[wmproto.NodeID]time.Time) (pathIssueDecision, coord.ScheduleStatus) {
	if root == (wmproto.NodeID{}) || proof == nil || now.IsZero() ||
		policy.MaxAge <= 0 || nextID == 0 || !local.Verified ||
		!freshPathEvidenceAt(now, policy.MaxAge, local.ObservedAt) {
		return pathIssueDecision{}, coord.ScheduleInvalidInput
	}
	rootBSSIDs := make([][6]byte, 0, len(local.APBSS))
	for _, ap := range local.APBSS {
		rootBSSIDs = append(rootBSSIDs, ap.BSSID)
	}
	reports := make([]pathReportExtras, 0, len(nodes))
	byID := make(map[wmproto.NodeID]controller.Node, len(nodes))
	duplicate := make(map[wmproto.NodeID]bool)
	for _, n := range nodes {
		if !freshPathReport(n, now, policy.MaxAge) || n.Boot == (wmproto.BootID{}) ||
			n.Sequence == 0 || !n.HasPathTelemetry {
			continue
		}
		if _, exists := byID[n.ID]; exists {
			duplicate[n.ID] = true
		}
		byID[n.ID] = n
		reports = append(reports, pathReportExtras{Node: n.ID, Boot: n.Boot,
			Sequence: n.Sequence, Extras: n.PathTelemetry, Authenticated: true})
	}
	for id := range duplicate {
		delete(byID, id)
	}
	candidates := pathCandidateEdgesFromReports(root, local, nodes, reports, now, policy.MaxAge)
	currentEdges := pathEdgesFromReports(root, rootBSSIDs, nodes, now, policy.MaxAge)
	all := append(append([]coord.PathEdge(nil), candidates...), currentEdges...)
	current := make(map[wmproto.NodeID]coord.ParentState, len(applied))
	for id, a := range applied {
		if a.Verified && freshPathEvidenceAt(now, policy.MaxAge, a.SeenAt) {
			current[id] = coord.ParentState{Parent: a.Parent, SwitchedAt: a.SwitchedAt}
		}
	}
	choices := coord.PlanParents(root, now, all, current,
		coord.ParentPolicy{MaxAge: policy.MaxAge, MinGain: 1, HoldDown: policy.HoldDown})
	owners := collectPathOwners(root, local, byID)
	if policy.ExploreDegraded {
		// Scan observations have no measured capacity. A degraded current
		// link may justify one guarded experiment even when the alternate
		// adds a hop. The exact target is still checked below, and the
		// scheduler verifies its current rootward path and loop safety.
		choices = degradedExplorationChoices(choices, byID, applied, owners,
			candidates, now, policy.MaxAge)
	}
	var decision pathIssueDecision
	_, status := coord.NextEligibleParentSwitch(root, now, now, choices, candidates,
		applied, nil, nextID, policy, func(intent coord.PendingParentSwitch) bool {
			if last := lastAttempt[intent.Node]; policy.ExploreDegraded && policy.HoldDown > 0 &&
				!last.IsZero() && (now.Before(last) || now.Sub(last) < policy.HoldDown) {
				return false
			}
			child, found := byID[intent.Node]
			if !found {
				return false
			}
			var ok bool
			decision, ok = qualifyPathDirective(child, intent, owners, proof, now, policy)
			return ok
		})
	return decision, status
}

func qualifyPathDirective(child controller.Node, intent coord.PendingParentSwitch, owners map[[6]byte]ownedPathAP,
	proof parentSideReadback, now time.Time, policy coord.SwitchSchedulePolicy) (pathIssueDecision, bool) {
	if child.PathOutcome != (wmproto.PathOutcome{}) ||
		!child.PathTelemetry.DirectiveState.Present || child.PathTelemetry.DirectiveState.TrialActive ||
		child.NumRadios < 0 || child.NumRadios > len(child.Radios) ||
		child.NumLinks < 0 || child.NumLinks > len(child.Links) ||
		child.PathTelemetry.NumCandidates < 0 || child.PathTelemetry.NumCandidates > len(child.PathTelemetry.Candidates) {
		return pathIssueDecision{}, false
	}
	from, ok := currentChildLink(child, intent.From, owners)
	// A failed or rolled-back trial must be reconciled against the old
	// parent's independent station readback. Root-only proof cannot resolve
	// a child that currently belongs to an uninstrumented remote parent.
	if !ok || !proof.CanObserve(intent.Node, intent.From, from) {
		return pathIssueDecision{}, false
	}
	readiness := child.PathTelemetry.TrialReadiness
	if !readiness.Present || readiness.CurrentBSSID != from {
		return pathIssueDecision{}, false
	}
	var target pathtelemetry.Candidate
	matches := 0
	for i := 0; i < child.PathTelemetry.NumCandidates; i++ {
		c := child.PathTelemetry.Candidates[i]
		// A parent can own multiple BSSIDs. Only the one whose exact local
		// readiness was independently proven is a command candidate; a
		// duplicate record for that BSSID remains ambiguous below.
		if c.BSSID != readiness.TargetBSSID || c.Radio != readiness.Radio ||
			c.FrequencyMHz != readiness.FrequencyMHz {
			continue
		}
		owner, ok := owners[c.BSSID]
		if !ok || owner.ambiguous || owner.node != intent.To {
			continue
		}
		if _, eligible := coord.EligibleCandidatePath(now, policy.MaxAge, coord.CandidatePathEvidence{
			Child: intent.Node, Parent: intent.To,
			ChildRadios: child.Radios[:child.NumRadios], ParentRadios: owner.radios,
			ChildReportAt: child.LastReport, ParentReportAt: owner.at,
			ParentAP: owner.ap, ParentAPAt: owner.at,
			Candidate: c, CandidateReportAt: child.LastReport, Verified: true,
		}); !eligible {
			continue
		}
		matches++
		target = c
	}
	if matches != 1 ||
		!proof.CanObserve(intent.Node, intent.To, target.BSSID) ||
		backhaulRadioInMLD(child, target.Radio) ||
		policy.TrialTimeout <= 0 || policy.TrialTimeout > time.Duration(wmproto.MaxPathTrialSeconds)*time.Second {
		return pathIssueDecision{}, false
	}
	if policy.ExploreDegraded {
		if !readiness.ServiceMeasureReady {
			return pathIssueDecision{}, false
		}
		var current wmproto.LinkRecord
		matches := 0
		for i := 0; i < child.NumLinks; i++ {
			if child.Links[i].Peer == from && child.Links[i].Flags&wmproto.LinkBackhaul != 0 {
				current = child.Links[i]
				matches++
			}
		}
		if matches != 1 || !coord.AdmitDegradedTrial(now, child.LastReport,
			policy.MaxAge, current, target) {
			return pathIssueDecision{}, false
		}
	}
	seconds := uint16((policy.TrialTimeout + time.Second - 1) / time.Second)
	directive := wmproto.PathDirective{ID: intent.ID, TargetNode: intent.To, TargetBSSID: target.BSSID,
		Radio: target.Radio, FrequencyMHz: target.FrequencyMHz, TrialSeconds: seconds}
	if !child.ReadyForPathDirective(from, directive, now) {
		return pathIssueDecision{}, false
	}
	return pathIssueDecision{Node: intent.Node, Boot: child.Boot, ReportSeq: child.Sequence,
		FromBSSID: from, Scheduled: intent, Directive: directive}, true
}

func currentChildLink(n controller.Node, parent wmproto.NodeID,
	owners map[[6]byte]ownedPathAP) ([6]byte, bool) {
	count := 0
	var bssid [6]byte
	for i := 0; i < n.NumLinks; i++ {
		l := n.Links[i]
		if l.Flags&wmproto.LinkBackhaul == 0 || l.Flags&wmproto.LinkApprox != 0 ||
			l.Confidence < 200 || l.AgeMs > 3000 {
			continue
		}
		if backhaulRadioInMLD(n, l.LocalRadio) {
			return [6]byte{}, false
		}
		owner, ok := owners[l.Peer]
		if !ok || owner.ambiguous || owner.node != parent ||
			l.Flags&wmproto.LinkBidirectional == 0 {
			return [6]byte{}, false
		}
		count++
		if count == 1 {
			bssid = l.Peer
		} else if l.Peer != bssid {
			return [6]byte{}, false
		}
	}
	return bssid, count == 1
}

func backhaulRadioInMLD(n controller.Node, index uint8) bool {
	for i := 0; i < n.NumRadios; i++ {
		if n.Radios[i].Index == index && n.Radios[i].Flags&wmproto.RadioMLO != 0 {
			return true
		}
	}
	return false
}

func collectPathOwners(root wmproto.NodeID, local trustedRootPathAPs,
	nodes map[wmproto.NodeID]controller.Node) map[[6]byte]ownedPathAP {
	owners := make(map[[6]byte]ownedPathAP)
	add := func(id wmproto.NodeID, ap pathtelemetry.APBSS, at time.Time, radios []wmproto.RadioRecord) {
		if !validPathMAC(ap.BSSID) {
			return
		}
		if previous, found := owners[ap.BSSID]; found {
			previous.ambiguous = true
			owners[ap.BSSID] = previous
			return
		}
		owners[ap.BSSID] = ownedPathAP{node: id, ap: ap, at: at, radios: radios}
	}
	for _, ap := range local.APBSS {
		add(root, ap, local.ObservedAt, local.Radios)
	}
	for id, n := range nodes {
		if n.NumRadios < 0 || n.NumRadios > len(n.Radios) ||
			n.PathTelemetry.NumAPBSS < 0 || n.PathTelemetry.NumAPBSS > len(n.PathTelemetry.APBSS) {
			continue
		}
		for i := 0; i < n.PathTelemetry.NumAPBSS; i++ {
			add(id, n.PathTelemetry.APBSS[i], n.LastReport, n.Radios[:n.NumRadios])
		}
	}
	return owners
}
