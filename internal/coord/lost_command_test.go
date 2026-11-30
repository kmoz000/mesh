package coord

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

func TestLostCommandResolvedRequiresIndependentNewerProof(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 10, 0, time.UTC)
	issued := now.Add(-5 * time.Second)
	boot, controller := wmproto.BootID{1}, wmproto.BootID{2}
	exchange := wmproto.ExchangeID{3}
	pending := PendingParentSwitch{ID: 7, Node: wmproto.NodeID{4}, From: wmproto.NodeID{2}, To: wmproto.NodeID{3}, IssuedAt: issued, Deadline: issued.Add(3 * time.Second)}
	applied := map[wmproto.NodeID]AppliedParent{pending.Node: {Parent: pending.From, SeenAt: now, Verified: true}}
	proof := LostCommandProof{Node: pending.Node, AgentBoot: boot, ControllerBoot: controller, Exchange: exchange,
		ReportSeq: 12, HighestAcceptedID: 6, Present: true, SeenAt: now, Verified: true}
	check := func(name string, p LostCommandProof, a map[wmproto.NodeID]AppliedParent, want bool) {
		t.Helper()
		if got := LostCommandResolved(now, pending, 11, p, boot, controller, exchange, a, 10*time.Second); got != want {
			t.Fatalf("%s: got %v want %v", name, got, want)
		}
	}
	check("valid", proof, applied, true)
	for name, change := range map[string]func(*LostCommandProof){
		"no explicit state":     func(p *LostCommandProof) { p.Present = false },
		"unauthenticated":       func(p *LostCommandProof) { p.Verified = false },
		"same sequence":         func(p *LostCommandProof) { p.ReportSeq = 11 },
		"old sequence":          func(p *LostCommandProof) { p.ReportSeq = 10 },
		"accepted":              func(p *LostCommandProof) { p.HighestAcceptedID = pending.ID },
		"newer acceptance":      func(p *LostCommandProof) { p.HighestAcceptedID = pending.ID + 1 },
		"active trial":          func(p *LostCommandProof) { p.TrialActive = true },
		"other agent boot":      func(p *LostCommandProof) { p.AgentBoot = wmproto.BootID{9} },
		"other controller boot": func(p *LostCommandProof) { p.ControllerBoot = wmproto.BootID{9} },
		"other exchange":        func(p *LostCommandProof) { p.Exchange = wmproto.ExchangeID{9} },
		"other node":            func(p *LostCommandProof) { p.Node = wmproto.NodeID{9} },
		"issue time boundary":   func(p *LostCommandProof) { p.SeenAt = issued },
		"stale proof":           func(p *LostCommandProof) { p.SeenAt = now.Add(-11 * time.Second) },
	} {
		p := proof
		change(&p)
		check(name, p, applied, false)
	}
	for name, state := range map[string]AppliedParent{
		"unverified parent":    {Parent: pending.From, SeenAt: now, Verified: false},
		"changed parent":       {Parent: pending.To, SeenAt: now, Verified: true},
		"observation at issue": {Parent: pending.From, SeenAt: issued, Verified: true},
		"stale observation":    {Parent: pending.From, SeenAt: now.Add(-11 * time.Second), Verified: true},
	} {
		check(name, proof, map[wmproto.NodeID]AppliedParent{pending.Node: state}, false)
	}
}
