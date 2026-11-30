package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type fixedParentProof struct {
	node, parent wmproto.NodeID
	bssid        [6]byte
	at           time.Time
	target       [6]byte
	ready        bool
	sourceReady  bool
}

func (p fixedParentProof) CanObserve(node, parent wmproto.NodeID, bssid [6]byte) bool {
	return p.ready && node == p.node &&
		(parent == p.parent && bssid == p.bssid && p.sourceReady ||
			parent != p.parent && bssid == p.target)
}
func (p fixedParentProof) Observe(node, parent wmproto.NodeID, bssid [6]byte, _ time.Time) (time.Time, bool) {
	return p.at, p.CanObserve(node, parent, bssid)
}

type fakePathControl struct {
	armed    pathIssueDecision
	trial    controller.PathTrial
	active   bool
	resolved bool
}

func (f *fakePathControl) ArmPathDirective(id wmproto.NodeID, boot wmproto.BootID,
	seq uint64, from [6]byte, d wmproto.PathDirective, now time.Time) error {
	f.armed = pathIssueDecision{Node: id, Boot: boot, ReportSeq: seq,
		FromBSSID: from, Directive: d}
	f.trial = controller.PathTrial{Directive: d, AgentBoot: boot, FromBSSID: from,
		QueuedAt: now, FirstIssuedAt: now}
	f.active = true
	return nil
}
func (f *fakePathControl) PendingPathTrial(_ wmproto.NodeID) (controller.PathTrial, bool) {
	return f.trial, f.active
}
func (f *fakePathControl) HasPendingPathTrial() bool { return f.active }
func (f *fakePathControl) ExpireUnissuedPathDirective(id wmproto.NodeID, boot wmproto.BootID, directiveID uint64, now time.Time) bool {
	if f.active && f.armed.Node == id && f.trial.AgentBoot == boot && f.trial.Directive.ID == directiveID &&
		f.trial.FirstIssuedAt.IsZero() && now.After(f.trial.QueuedAt.Add(10*time.Second)) {
		f.active = false
		return true
	}
	return false
}
func (f *fakePathControl) ResolvePathDirective(_ wmproto.NodeID, observed [6]byte, at, now time.Time) error {
	if at.IsZero() || at.After(now) || observed != f.trial.Outcome.ObservedBSSID {
		return controller.ErrPathNotReady
	}
	f.active, f.resolved = false, true
	return nil
}

func pathDecisionFixture() (wmproto.NodeID, trustedRootPathAPs, []controller.Node,
	map[wmproto.NodeID]coord.AppliedParent, fixedParentProof, time.Time, coord.SwitchSchedulePolicy) {
	now, root, local, nodes, reports := candidateEdgeFixture()
	relay, leaf := nodes[0].ID, nodes[1].ID
	for i := range nodes {
		nodes[i].HasPathTelemetry = true
		nodes[i].PathTelemetry = reports[i].Extras
		nodes[i].PathTelemetry.DirectiveState.Present = true
	}
	nodes[0].Links[0] = wmproto.LinkRecord{LocalRadio: 2, Peer: local.APBSS[0].BSSID,
		Confidence: 220, Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
	nodes[0].NumLinks = 1
	relayAP := reports[0].Extras.APBSS[0]
	nodes[1].Links[0] = wmproto.LinkRecord{LocalRadio: 3, Peer: relayAP.BSSID,
		Confidence: 220, Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
	nodes[1].NumLinks = 1
	nodes[1].PathTelemetry.Candidates[0] = pathtelemetry.Candidate{Radio: 3,
		BSSID: local.APBSS[0].BSSID, FrequencyMHz: local.APBSS[0].FrequencyMHz,
		SSID: local.APBSS[0].SSID, Security: local.APBSS[0].Security,
		SignalDBm: -48, AgeMS: 100}
	nodes[1].PathTelemetry.TrialReadiness = pathtelemetry.TrialReadiness{Present: true,
		Radio: 3, CurrentBSSID: relayAP.BSSID,
		TargetBSSID:  local.APBSS[0].BSSID,
		FrequencyMHz: local.APBSS[0].FrequencyMHz}
	applied := map[wmproto.NodeID]coord.AppliedParent{
		relay: {Parent: root, SeenAt: now.Add(-time.Second), Verified: true},
		leaf:  {Parent: relay, SeenAt: now.Add(-time.Second), Verified: true},
	}
	proof := fixedParentProof{node: leaf, parent: relay, bssid: relayAP.BSSID,
		at: now.Add(-time.Second), target: local.APBSS[0].BSSID, ready: true, sourceReady: true}
	policy := coord.SwitchSchedulePolicy{MaxAge: 3 * time.Second,
		TrialTimeout: 8 * time.Second, HoldDown: 0}
	return root, local, nodes, applied, proof, now, policy
}

func TestAdaptiveParentTrialOnlyExploresDegradedFreshPath(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	policy.ExploreDegraded = true
	nodes[1].PathTelemetry.TrialReadiness.ServiceMeasureReady = true
	if _, status := choosePathDirective(root, local, nodes, applied, proof, now, 1, policy, nil); status == coord.ScheduleReady {
		t.Fatal("healthy current path admitted")
	}
	nodes[1].Links[0].RetryPermil = 180
	if _, status := choosePathDirective(root, local, nodes, applied, proof, now, 1, policy, nil); status != coord.ScheduleReady {
		t.Fatalf("fresh degraded path denied: %s", status)
	}
	nodes[1].PathTelemetry.Candidates[0].AgeMS = 3001
	if _, status := choosePathDirective(root, local, nodes, applied, proof, now, 1, policy, nil); status == coord.ScheduleReady {
		t.Fatal("stale candidate admitted")
	}
}

func TestDegradedDirectLinkCanTrialLongerRootwardAlternate(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	leaf, relay := nodes[1].ID, nodes[0].ID
	rootBSSID := local.APBSS[0].BSSID
	relayAP := nodes[0].PathTelemetry.APBSS[0]
	// The leaf currently has one direct hop to root. A scan of the relay AP
	// has no measured service capacity, so the ordinary hop planner retains
	// root even though this link has freshly observed retry trouble.
	applied[leaf] = coord.AppliedParent{Parent: root, SeenAt: now.Add(-time.Second), Verified: true}
	nodes[1].Links[0].Peer = rootBSSID
	nodes[1].Links[0].RetryPermil = 180
	nodes[1].PathTelemetry.Candidates[0] = pathtelemetry.Candidate{Radio: 3,
		BSSID: relayAP.BSSID, FrequencyMHz: relayAP.FrequencyMHz,
		SSID: relayAP.SSID, Security: relayAP.Security, SignalDBm: -48, AgeMS: 100}
	nodes[1].PathTelemetry.TrialReadiness.CurrentBSSID = rootBSSID
	nodes[1].PathTelemetry.TrialReadiness.TargetBSSID = relayAP.BSSID
	proof.parent, proof.bssid, proof.target = root, rootBSSID, relayAP.BSSID
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("hop planner unexpectedly selected unmeasured longer path: %+v", d)
	}
	policy.ExploreDegraded = true
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("unmeasured exploratory target admitted: %+v", d)
	}
	nodes[1].PathTelemetry.TrialReadiness.ServiceMeasureReady = true
	d, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil)
	if status != coord.ScheduleReady || d.Node != leaf || d.Directive.TargetNode != relay ||
		d.Directive.TargetBSSID != relayAP.BSSID {
		t.Fatalf("degraded link failed to trial exact rootward alternate: %s %+v", status, d)
	}
	// The exploratory target must have a separately observed path to root.
	delete(applied, relay)
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("unrooted alternate admitted: %+v", d)
	}
	applied[relay] = coord.AppliedParent{Parent: root, SeenAt: now.Add(-time.Second), Verified: true}
	nodes[1].Links[0].RetryPermil = 0
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("healthy direct link explored: %+v", d)
	}
	readiness := &nodes[1].PathTelemetry.TrialReadiness
	readiness.SlowService = pathtelemetry.SlowServiceEvidence{Samples: 3, BudgetMS: 5, MinConnectMS: 12, OldestAgeMS: 2000}
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status != coord.ScheduleReady || d.Directive.TargetBSSID != relayAP.BSSID {
		t.Fatalf("eligible measured alternative missing: %v %+v", status, d)
	}
	readiness.SlowService.OldestAgeMS = 10000
	nodes[1].LastReport = now.Add(-time.Second)
	if _, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status == coord.ScheduleReady {
		t.Fatal("stale source-path evidence admitted")
	}
	readiness.SlowService.OldestAgeMS = 2000
	nodes[1].PathTelemetry.Candidates[0].SignalDBm = -82
	if _, status := choosePathDirective(root, local, nodes, applied, proof, now, 7, policy, nil); status == coord.ScheduleReady {
		t.Fatal("weak target admitted from slow source service")
	}
}

func TestAdaptiveParentRetryCooldown(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	policy.ExploreDegraded = true
	nodes[1].PathTelemetry.TrialReadiness.ServiceMeasureReady = true
	policy.HoldDown = 30 * time.Second
	nodes[1].Links[0].RetryPermil = 180
	c := &fakePathControl{}
	a := newControllerPathActor(root, c, proof, policy)
	a.lastAttempt[nodes[1].ID] = now.Add(-time.Second)
	if status := a.Tick(local, nodes, applied, now); status == coord.ScheduleReady || c.active {
		t.Fatalf("cooldown admitted repeat trial: %s", status)
	}
}

func TestChoosePathDirectiveRequiresIndependentTargetReadback(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	d, status := choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil)
	if status != coord.ScheduleReady || d.Node != nodes[1].ID ||
		d.Directive.TargetNode != root || d.Directive.TargetBSSID != local.APBSS[0].BSSID ||
		d.FromBSSID != proof.bssid || d.Directive.Radio != 3 ||
		d.Directive.TrialSeconds != 8 || d.Boot != nodes[1].Boot ||
		d.ReportSeq != nodes[1].Sequence {
		t.Fatalf("wrong directive status=%s decision=%+v", status, d)
	}
	if _, status = choosePathDirective(root, local, nodes, applied, nil, now, 17, policy, nil); status == coord.ScheduleReady {
		t.Fatal("nil parent-side proof authorized directive")
	}
	proof.ready = false
	if _, status = choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status == coord.ScheduleReady {
		t.Fatal("unavailable parent-side proof authorized directive")
	}
	proof.ready = true
	proof.sourceReady = false
	if _, status = choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status == coord.ScheduleReady {
		t.Fatal("unobservable old parent authorized an unresolvable trial")
	}
	proof.sourceReady = true
	proof.target = pathTestMAC(99)
	if _, status = choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status == coord.ScheduleReady {
		t.Fatal("target parent cannot be observed")
	}
}

func TestRotatedReadinessExposesVerifiedDirectRootPath(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	// The station hears a stronger BSS with no authenticated AP owner. The
	// root's weaker BSS is a verified one-hop candidate in the same Report.
	direct := nodes[1].PathTelemetry.Candidates[0]
	strongUnowned := direct
	strongUnowned.BSSID = pathTestMAC(99)
	strongUnowned.SignalDBm = -35
	nodes[1].PathTelemetry.Candidates[1] = strongUnowned
	nodes[1].PathTelemetry.NumCandidates = 2
	nodes[1].PathTelemetry.TrialReadiness.TargetBSSID = strongUnowned.BSSID
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 19, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("unowned readiness BSSID issued a directive: %+v", d)
	}
	nodes[1].PathTelemetry.TrialReadiness.TargetBSSID = direct.BSSID
	d, status := choosePathDirective(root, local, nodes, applied, proof, now, 19, policy, nil)
	if status != coord.ScheduleReady || d.Directive.TargetNode != root || d.Directive.TargetBSSID != direct.BSSID {
		t.Fatalf("verified shorter root path remained blocked: %s %+v", status, d)
	}
	// Once independently observed on the direct root, the same proposal is
	// no longer a move; cycling readiness cannot create a redundant switch.
	applied[nodes[1].ID] = coord.AppliedParent{Parent: root, SeenAt: now, SwitchedAt: now, Verified: true}
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 20, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("rotated readiness repeated an already applied move: %+v", d)
	}
}

// A leaf currently reaches root via two relays. It hears the root AP as
// well, but its station can only arm one exact BSSID in this report.
func TestChooseReadyShorterPathOnAppliedTree(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	leaf := &nodes[1]
	original := nodes[0].ID
	alternate := nodes[0]
	alternate.ID, alternate.Boot = pathTestID(4), wmproto.BootID{4}
	alternate.PathTelemetry.APBSS[0].BSSID = pathTestMAC(4)
	alternateAP := alternate.PathTelemetry.APBSS[0].BSSID
	// Original relay forwards through the alternate. The leaf can skip it.
	nodes[0].Links[0].Peer = alternateAP
	applied[original] = coord.AppliedParent{Parent: alternate.ID, SeenAt: now, Verified: true}
	applied[alternate.ID] = coord.AppliedParent{Parent: root, SeenAt: now, Verified: true}
	leaf.PathTelemetry.Candidates[1] = leaf.PathTelemetry.Candidates[0]
	leaf.PathTelemetry.Candidates[1].BSSID = alternateAP
	leaf.PathTelemetry.NumCandidates = 2
	leaf.PathTelemetry.TrialReadiness.TargetBSSID = alternateAP
	proof.target = alternateAP
	nodes = append(nodes, alternate)
	d, status := choosePathDirective(root, local, nodes, applied, proof, now, 8, policy, nil)
	if status != coord.ScheduleReady || d.Directive.TargetNode != alternate.ID || d.Directive.TargetBSSID != alternateAP {
		t.Fatalf("unarmed direct scan masked ready three-to-two-hop move: %s %+v", status, d)
	}

	// Both relays now reach the root directly. A scan cannot justify a
	// sideways move between equal-length healthy paths.
	nodes[0].Links[0].Peer = local.APBSS[0].BSSID
	applied[original] = coord.AppliedParent{Parent: root, SeenAt: now, Verified: true}
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 9, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("equal-length move admitted: %+v", d)
	}
	// The alternate still sees the root, but its actual next hop is the
	// original relay. Moving would increase the leaf's path length.
	nodes[2].Links[0].Peer = nodes[0].PathTelemetry.APBSS[0].BSSID
	applied[alternate.ID] = coord.AppliedParent{Parent: original, SeenAt: now, Verified: true}
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 10, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("unapplied upstream shortcut authorized a longer path: %+v", d)
	}
}

func TestChoosePathDirectiveFailsClosedOnStaleAmbiguousOrUnsupportedEvidence(t *testing.T) {
	cases := map[string]func(*trustedRootPathAPs, []controller.Node, *fixedParentProof, time.Time){
		"stale root AP": func(l *trustedRootPathAPs, _ []controller.Node, _ *fixedParentProof, now time.Time) {
			l.ObservedAt = now.Add(-4 * time.Second)
		},
		"stale child": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, now time.Time) {
			n[1].LastReport = now.Add(-4 * time.Second)
		},
		"unknown PMF": func(l *trustedRootPathAPs, _ []controller.Node, _ *fixedParentProof, _ time.Time) {
			l.APBSS[0].Security.PMFKnown = false
		},
		"wrong radio band": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].Radios[0].Band = coord.Band5
		},
		"ambiguous owner": func(l *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[0].PathTelemetry.APBSS[0].BSSID = l.APBSS[0].BSSID
		},
		"ambiguous current": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].Links[1] = n[1].Links[0]
			n[1].NumLinks = 2
		},
		"active prior trial": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].PathTelemetry.DirectiveState.TrialActive = true
		},
		"absent trial readiness": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].PathTelemetry.TrialReadiness.Present = false
		},
		"wrong readiness source": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].PathTelemetry.TrialReadiness.CurrentBSSID = pathTestMAC(99)
		},
		"wrong readiness target": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].PathTelemetry.TrialReadiness.TargetBSSID = pathTestMAC(99)
		},
		"wrong readiness radio": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].PathTelemetry.TrialReadiness.Radio++
		},
		"wrong readiness frequency": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].PathTelemetry.TrialReadiness.FrequencyMHz++
		},
		"MLO current link": func(_ *trustedRootPathAPs, n []controller.Node, _ *fixedParentProof, _ time.Time) {
			n[1].Radios[0].Flags |= wmproto.RadioMLO
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
			edit(&local, nodes, &proof, now)
			if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status == coord.ScheduleReady {
				t.Fatalf("unsafe directive: %+v", d)
			}
		})
	}
}

func TestChoosePathDirectiveUsesObservedFiveGHzOneRadioProfile(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	// The same planner accepts a single 5 GHz 80 MHz backhaul radio. It does
	// not require EHT, MLO, a second radio, or a fixed 6 GHz width.
	for i := range local.Radios {
		local.Radios[i].Band, local.Radios[i].Width, local.Radios[i].Channel = coord.Band5, 80, 36
	}
	local.APBSS[0].FrequencyMHz = 5180
	for i := range nodes {
		nodes[i].Radios[0].Band, nodes[i].Radios[0].Width, nodes[i].Radios[0].Channel = coord.Band5, 80, 36
		nodes[i].PathTelemetry.Candidates[0].FrequencyMHz = 5180
	}
	nodes[0].PathTelemetry.APBSS[0].FrequencyMHz = 5180
	nodes[1].PathTelemetry.TrialReadiness.FrequencyMHz = 5180
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status != coord.ScheduleReady || d.Directive.FrequencyMHz != 5180 {
		t.Fatalf("observed 5 GHz profile rejected: status=%s decision=%+v", status, d)
	}
}

func TestChoosePathDirectiveUsesOnlySelectedRadioOnTwoRadioNode(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	nodes[1].NumRadios = 2
	nodes[1].Radios[1] = wmproto.RadioRecord{Index: 4, Band: coord.Band5,
		Channel: 149, Width: 80, Flags: wmproto.RadioBackhaul}
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status != coord.ScheduleReady || d.Directive.Radio != 3 {
		t.Fatalf("second radio changed selected candidate: status=%s decision=%+v", status, d)
	}
}

func TestChoosePathDirectiveSelectsReadyBSSIDFromMultiBSSParent(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	other := local.APBSS[0]
	other.BSSID = pathTestMAC(98)
	local.APBSS = append(local.APBSS, other)
	nodes[1].PathTelemetry.Candidates[1] = pathtelemetry.Candidate{
		Radio: 3, BSSID: other.BSSID, FrequencyMHz: other.FrequencyMHz,
		SSID: other.SSID, Security: other.Security, SignalDBm: -48, AgeMS: 100,
	}
	nodes[1].PathTelemetry.NumCandidates = 2
	d, status := choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil)
	if status != coord.ScheduleReady || d.Directive.TargetBSSID != proof.target {
		t.Fatalf("exact ready BSSID among two eligible APs rejected: status=%s decision=%+v", status, d)
	}
	// Two independent candidate records claiming the exact same ready BSSID
	// remain ambiguous and must not authorize a command.
	nodes[1].PathTelemetry.Candidates[1] = nodes[1].PathTelemetry.Candidates[0]
	if d, status := choosePathDirective(root, local, nodes, applied, proof, now, 17, policy, nil); status == coord.ScheduleReady {
		t.Fatalf("duplicate exact candidate authorized: %+v", d)
	}
}

func TestControllerPathActorNeverRetriesLostCommandOrSelfReportedOutcome(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	c := &fakePathControl{}
	a := newControllerPathActor(root, c, proof, policy)
	if a == nil || a.Tick(local, nodes, applied, now) != coord.ScheduleReady || c.armed.Directive.ID != 1 {
		t.Fatalf("initial arm failed: actor=%+v command=%+v", a, c.armed)
	}
	if status := a.Tick(local, nodes, applied, now.Add(time.Second)); status != coord.SchedulePending || a.nextID != 2 {
		t.Fatalf("active command was reissued: status=%s next=%d", status, a.nextID)
	}
	if status := a.Tick(local, nodes, applied, now.Add(9*time.Second)); status != coord.ScheduleReconcileRequired || a.nextID != 2 {
		t.Fatalf("lost command auto retried: status=%s next=%d", status, a.nextID)
	}
	c.trial.Outcome = wmproto.PathOutcome{ID: 1, Status: wmproto.PathOutcomeApplied,
		ObservedBSSID: local.APBSS[0].BSSID}
	c.trial.OutcomeAt = now.Add(10 * time.Second)
	// A child outcome alone cannot free the slot. The independent parent-side
	// readback is stale relative to this reconciliation tick.
	if status := a.Tick(local, nodes, applied, now.Add(10*time.Second)); status != coord.ScheduleReconcileRequired || c.resolved {
		t.Fatalf("child outcome alone resolved: status=%s", status)
	}
	proof.at = now.Add(9500 * time.Millisecond)
	a.proof = proof
	if status := a.Tick(local, nodes, applied, now.Add(10*time.Second)); status != coord.ScheduleReconcileRequired || c.resolved {
		t.Fatalf("pre-outcome parent sighting resolved: status=%s", status)
	}
	proof.at = now.Add(10*time.Second + 100*time.Millisecond) // readback follows tick timestamp
	a.proof = proof
	if status := a.Tick(local, nodes, applied, now.Add(10*time.Second)); status != coord.ScheduleReady || !c.resolved || a.pending != nil {
		t.Fatalf("independent proof did not resolve: status=%s actor=%+v", status, a)
	}
}

type boundParentProof map[wmproto.NodeID]fixedParentProof

func (p boundParentProof) CanObserve(node, parent wmproto.NodeID, bssid [6]byte) bool {
	return p[node].CanObserve(node, parent, bssid)
}
func (p boundParentProof) Observe(node, parent wmproto.NodeID, bssid [6]byte, now time.Time) (time.Time, bool) {
	return p[node].Observe(node, parent, bssid, now)
}

func TestAutomaticParentSkipsIneligibleSibling(t *testing.T) {
	for _, reason := range []string{"missing readiness", "missing binding", "expired scan", "cooldown"} {
		t.Run(reason, func(t *testing.T) {
			root, local, nodes, applied, firstProof, now, policy := pathDecisionFixture()
			first := nodes[1].ID
			second := nodes[1]
			second.ID, second.Boot = pathTestID(4), wmproto.BootID{4}
			nodes = append(nodes, second)
			applied[second.ID] = applied[first]
			proof := boundParentProof{first: firstProof}
			secondProof := firstProof
			secondProof.node = second.ID
			proof[second.ID] = secondProof
			policy.MaxAge = 10 * time.Second
			control := &fakePathControl{}
			actor := newControllerPathActor(root, control, proof, policy)
			switch reason {
			case "missing readiness":
				nodes[1].PathTelemetry.TrialReadiness.Present = false
			case "missing binding":
				delete(proof, first)
			case "expired scan":
				nodes[1].PathTelemetry.Candidates[0].AgeMS = 2500
			case "cooldown":
				actor.policy.ExploreDegraded = true
				actor.policy.HoldDown = 30 * time.Second
				actor.lastAttempt[first] = now.Add(-time.Second)
				for i := 1; i < len(nodes); i++ {
					nodes[i].Links[0].RetryPermil = 180
					nodes[i].PathTelemetry.TrialReadiness.ServiceMeasureReady = true
				}
			}
			if status := actor.Tick(local, nodes, applied, now); status != coord.ScheduleReady ||
				control.armed.Node != second.ID || control.armed.Directive.TargetNode != root {
				t.Fatalf("eligible sibling did not receive directive: %s %+v", status, control.armed)
			}
		})
	}
}

func TestAutomaticParentReleasesNeverIssuedCommand(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	control := &fakePathControl{}
	actor := newControllerPathActor(root, control, proof, policy)
	if status := actor.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	control.trial.FirstIssuedAt = time.Time{}
	actor.Tick(local, nodes, applied, now.Add(11*time.Second))
	if control.active || actor.pending != nil || actor.nextID != 2 {
		t.Fatal("expired unsent directive retained the mesh-wide slot or reused its ID")
	}
}

func TestUnissuedParentTrialAllowsFreshProposalAfterExpiry(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	policy.ExploreDegraded = true
	policy.HoldDown = 30 * time.Second
	nodes[1].Links[0].RetryPermil = 180
	nodes[1].PathTelemetry.TrialReadiness.ServiceMeasureReady = true
	control := &fakePathControl{}
	actor := newControllerPathActor(root, control, proof, policy)
	if status := actor.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	control.trial.FirstIssuedAt = time.Time{}
	next := now.Add(11 * time.Second)
	actor.Tick(local, nodes, applied, next)
	local.ObservedAt = next
	for i := range nodes {
		nodes[i].LastReport = next
		nodes[i].Sequence++
		parent := applied[nodes[i].ID]
		parent.SeenAt = next
		applied[nodes[i].ID] = parent
	}
	if status := actor.Tick(local, nodes, applied, next); status != coord.ScheduleReady || control.armed.Directive.ID != 2 {
		t.Fatalf("fresh degraded path suppressed after unsent directive expired: %s id=%d", status, control.armed.Directive.ID)
	}
}

func TestParentHoldDownStartsAtFirstIssue(t *testing.T) {
	root, local, nodes, applied, proof, now, policy := pathDecisionFixture()
	policy.ExploreDegraded = true
	policy.HoldDown = 30 * time.Second
	nodes[1].Links[0].RetryPermil = 180
	nodes[1].PathTelemetry.TrialReadiness.ServiceMeasureReady = true
	control := &fakePathControl{}
	actor := newControllerPathActor(root, control, proof, policy)
	if status := actor.Tick(local, nodes, applied, now); status != coord.ScheduleReady {
		t.Fatal(status)
	}
	issued := now.Add(5 * time.Second)
	control.trial.FirstIssuedAt = issued
	actor.Tick(local, nodes, applied, issued.Add(time.Second))
	if actor.parentTrialAllowed(control.armed, issued.Add(policy.HoldDown-time.Nanosecond)) ||
		!actor.parentTrialAllowed(control.armed, issued.Add(policy.HoldDown)) {
		t.Fatal("child hold-down must run for the complete interval from first issue")
	}
}
