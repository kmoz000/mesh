package predict

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func adaptFixture(t *testing.T, healthy, failing int) (*ShadowAdapter, *AdaptStore, FeaturesV2) {
	t.Helper()
	f := FeaturesV2{}
	f[6] = 128
	f[9] = 128
	f[11] = 128
	f[12] = 128
	f[13] = 128
	f[14] = 128
	f[15] = 128
	f[16] = 128
	f[17] = 256
	f[22] = 256
	f[23] = 256
	f[24] = 256
	base := &MLPV2{WeightsSHA256: [32]byte{1}}
	base.W1[0][0], base.W1[1][1] = 256, 256
	base.W2[0][0], base.W2[1][1] = 256, 256
	base.W3[0][0], base.W3[2][1] = 256, 256
	quiet, outage := f, f
	quiet[0], outage[1] = 64, 64
	rows := make([]FrozenExample, 0, healthy+failing)
	for i := 0; i < healthy; i++ {
		rows = append(rows, FrozenExample{quiet, 0})
	}
	for i := 0; i < failing; i++ {
		rows = append(rows, FrozenExample{outage, 2})
	}
	store := &AdaptStore{Path: filepath.Join(t.TempDir(), "state", "adapt.json")}
	a, err := NewShadowAdapter(base, "kernel-boot-123", store, rows)
	if err != nil {
		t.Fatal(err)
	}
	return a, store, f
}

func probeFixture(t *testing.T, startUTC time.Time, outage bool) ([]byte, time.Time) {
	t.Helper()
	type row struct {
		Sequence      int      `json:"sequence"`
		SentAt        string   `json:"sent_at"`
		SentUptimeMs  float64  `json:"sent_uptime_ms"`
		ReplyUptimeMs *float64 `json:"reply_uptime_ms,omitempty"`
	}
	rows := make([]row, 200)
	for i := range rows {
		up := float64(1000 + i*100)
		rows[i] = row{Sequence: i + 1, SentAt: startUTC.Add(time.Duration(i) * 100 * time.Millisecond).Format(time.RFC3339Nano), SentUptimeMs: up}
		if !outage || i < 60 || i >= 63 {
			reply := up + 2
			rows[i].ReplyUptimeMs = &reply
		}
	}
	received := 200
	if outage {
		received = 197
	}
	doc := map[string]any{"source": "10.98.98.2", "target": "10.98.98.1", "interface": "wmbhsta0", "boot_id": "kernel-boot-123", "boot_id_end": "kernel-boot-123", "interval_ms": 100, "reply_wait_ms": 1000,
		"evidence_mode": "adaptation_v1", "evidence_complete": true, "route_verified_start": true, "route_verified_end": true, "run_sequence": 1000, "uptime_anchor_error_ms": 10,
		"timing_valid": true, "scheduler_misses": 0, "late_replies": 0, "sent": 200, "transmitted": 200, "received": received, "lost": 200 - received, "samples": rows}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b, startUTC.Add(20 * time.Second)
}

func adaptPair(t *testing.T, f FeaturesV2, outage bool, start time.Time) (ShadowProposal, IndependentOutcome, time.Time) {
	raw, now := probeFixture(t, start, outage)
	p := ShadowProposal{BootID: "kernel-boot-123", LinkID: "radio3/peer", Radio: 3, PeerMAC: "02037f12dddf", Interface: "wmbhsta0", Source: "10.98.98.2", Target: "10.98.98.1", Sequence: 1, AtUptimeMs: 2000, Features: f, DeterministicHighConfidence: true, GPSAvailable: false}
	if outage {
		p.DeterministicSeverity = SeverityFailing
	}
	event := eventFixture(p)
	o := IndependentOutcome{BootID: p.BootID, LinkID: p.LinkID, Radio: p.Radio, PeerMAC: p.PeerMAC, Interface: p.Interface, Source: p.Source, Target: p.Target, Sequence: 1000, ProposalSequence: 1, ProbeJSON: raw, DeterministicEventJSON: event, NaturalObservationAttested: true}
	o.ActionJournalJSON = journalFixture(p, 1000, 20900)
	return p, o, now
}

func journalFixture(p ShadowProposal, start, end float64) []byte {
	b, _ := json.Marshal(map[string]any{"origin": "local_action_journal", "version": 2, "scope": "all_link_actions", "external_owners": "covered", "boot_id": p.BootID,
		"link_id": p.LinkID, "radio": p.Radio, "peer_mac": p.PeerMAC, "interface": p.Interface,
		"source": p.Source, "target": p.Target, "coverage_start_uptime_ms": start,
		"coverage_end_uptime_ms": end, "first_sequence": 1, "last_sequence": 1,
		"complete": true, "events": []any{}})
	return b
}

func eventFixture(p ShadowProposal) []byte {
	b, _ := json.Marshal(map[string]any{"type": "predict_v2_deterministic_evidence", "target": p.Target, "uptime_error_ms": p.UptimeErrorMs, "features_q8_8": p.Features, "origin": "local_rules", "boot_id": p.BootID, "link_id": p.LinkID, "radio": p.Radio, "peer_mac": p.PeerMAC, "interface": p.Interface, "source": p.Source, "sequence": p.Sequence, "observed_uptime_ms": p.AtUptimeMs, "severity": p.DeterministicSeverity, "high_confidence": true})
	return b
}

func TestShadowAdaptGPSMissingPersistRestartReplayAndRollback(t *testing.T) {
	a, store, f := adaptFixture(t, 2, 2)
	p, o, now := adaptPair(t, f, true, time.Unix(100000, 0))
	result, err := a.Apply(p, o, now)
	if err != nil || !result.Updated || result.Version != 1 {
		t.Fatalf("GPS-missing verified update: %+v %v", result, err)
	}
	if a.Model().B3[2] != 2 || a.Model().B3[0] != -2 {
		t.Fatalf("head not bounded: %+v", a.Model().B3)
	}
	if a.Model().WeightsSHA256 != a.Model().digestWeights() {
		t.Fatal("adapted model digest does not identify effective weights")
	}
	loaded, err := NewShadowAdapter(a.base, a.boot, store, a.holdout)
	if err != nil || loaded.Version() != 1 || loaded.Model().B3 != a.Model().B3 {
		t.Fatalf("restart lost state: %+v %v", loaded, err)
	}
	if _, err := loaded.Apply(p, o, now.Add(time.Second)); err == nil || !strings.Contains(err.Error(), "replayed") {
		t.Fatalf("replay accepted: %v", err)
	}
	if err := loaded.Rollback(now.Add(16 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if loaded.Model().B3 != [3]int16{} {
		t.Fatalf("rollback did not restore base: %v", loaded.Model().B3)
	}
	reopened, err := NewShadowAdapter(a.base, a.boot, store, a.holdout)
	if err != nil || reopened.Model().B3 != [3]int16{} {
		t.Fatalf("rollback not durable: %v", err)
	}
	data, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-3] ^= 1
	if err := os.WriteFile(store.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(a.base.WeightsSHA256); err == nil {
		t.Fatal("tampered state accepted")
	}
}

func TestShadowAdaptRejectsPoisoningMissingFeaturesAndDrift(t *testing.T) {
	a, _, f := adaptFixture(t, 3, 2)
	// This holdout cannot distinguish healthy and failing traffic at f.
	// Improving the failing class must not compensate for lost healthy rows.
	for i := range a.holdout {
		a.holdout[i].Features = f
	}
	p, o, now := adaptPair(t, f, true, time.Unix(200000, 0))
	if r, err := a.Apply(p, o, now); err != nil || r.Reason != "holdout_rollback" || a.Version() != 0 {
		t.Fatalf("poisoning not rolled back: %+v %v", r, err)
	}
	cases := []struct {
		name   string
		change func(*ShadowProposal, *IndependentOutcome)
	}{
		{"suspected_jam", func(p *ShadowProposal, _ *IndependentOutcome) { p.SuspectedAttack = true }},
		{"injected_fault", func(p *ShadowProposal, _ *IndependentOutcome) { p.InjectedFault = true }},
		{"model_action", func(p *ShadowProposal, _ *IndependentOutcome) { p.ModelInfluenced = true }},
		{"substituted_features", func(p *ShadowProposal, _ *IndependentOutcome) { p.Features[0]++ }},
		{"substituted_event_target", func(p *ShadowProposal, o *IndependentOutcome) {
			other := *p
			other.Target = "10.0.0.9"
			o.DeterministicEventJSON = eventFixture(other)
		}},
		{"substituted_uptime_uncertainty", func(p *ShadowProposal, _ *IndependentOutcome) { p.UptimeErrorMs++ }},
		{"missing_action_journal", func(_ *ShadowProposal, o *IndependentOutcome) { o.ActionJournalJSON = nil }},
		{"unknown_external_ownership", func(_ *ShadowProposal, o *IndependentOutcome) {
			var j map[string]any
			_ = json.Unmarshal(o.ActionJournalJSON, &j)
			j["external_owners"] = "unobserved"
			o.ActionJournalJSON, _ = json.Marshal(j)
		}},
		{"legacy_unspecified_coverage", func(_ *ShadowProposal, o *IndependentOutcome) {
			var j map[string]any
			_ = json.Unmarshal(o.ActionJournalJSON, &j)
			j["version"] = 1
			delete(j, "scope")
			delete(j, "external_owners")
			o.ActionJournalJSON, _ = json.Marshal(j)
		}},
		{"absent_journal_events", func(p *ShadowProposal, o *IndependentOutcome) {
			var j map[string]any
			_ = json.Unmarshal(o.ActionJournalJSON, &j)
			delete(j, "events")
			o.ActionJournalJSON, _ = json.Marshal(j)
		}},
		{"radio_action", func(_ *ShadowProposal, o *IndependentOutcome) {
			var j map[string]any
			_ = json.Unmarshal(o.ActionJournalJSON, &j)
			j["events"] = []any{map[string]any{"sequence": 2, "at_uptime_ms": 5000, "action": "channel_change"}}
			o.ActionJournalJSON, _ = json.Marshal(j)
		}},
		{"missing_counter", func(p *ShadowProposal, _ *IndependentOutcome) { p.Features[23] = 0; p.Features[4] = 128 }},
		{"wrong_peer", func(_ *ShadowProposal, o *IndependentOutcome) { o.PeerMAC = "other" }},
		{"disagreement", func(p *ShadowProposal, _ *IndependentOutcome) { p.DeterministicSeverity = SeverityHealthy }},
		{"wrong_source", func(_ *ShadowProposal, o *IndependentOutcome) { o.Source = "10.0.0.9" }},
		{"journal_gap", func(_ *ShadowProposal, o *IndependentOutcome) {
			var j map[string]any
			_ = json.Unmarshal(o.ActionJournalJSON, &j)
			j["coverage_end_uptime_ms"] = float64(5000)
			o.ActionJournalJSON, _ = json.Marshal(j)
		}},
		{"probe_route_missing", func(_ *ShadowProposal, o *IndependentOutcome) {
			var d map[string]any
			_ = json.Unmarshal(o.ProbeJSON, &d)
			d["route_verified_end"] = false
			o.ProbeJSON, _ = json.Marshal(d)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pp, oo := p, o
			tc.change(&pp, &oo)
			if _, err := a.Apply(pp, oo, now); err == nil {
				t.Fatal("untrusted update accepted")
			}
		})
	}
	o.ProbeJSON = []byte(`{"fake":true}`)
	if _, err := a.Apply(p, o, now); err == nil {
		t.Fatal("fabricated probe accepted")
	}
}

func TestShadowAdaptWearIntervalAndDayBudget(t *testing.T) {
	a, store, f := adaptFixture(t, 2, 2)
	p, o, now := adaptPair(t, f, true, time.Unix(300000, 0))
	if _, err := a.Apply(p, o, now); err != nil {
		t.Fatal(err)
	}
	p.Sequence = 2
	o.ProposalSequence = 2
	raw, later := probeFixture(t, now.Add(time.Minute), true)
	var second map[string]any
	if err := json.Unmarshal(raw, &second); err != nil {
		t.Fatal(err)
	}
	for _, item := range second["samples"].([]any) {
		s := item.(map[string]any)
		s["sent_uptime_ms"] = s["sent_uptime_ms"].(float64) + 60000
		if reply, ok := s["reply_uptime_ms"]; ok {
			s["reply_uptime_ms"] = reply.(float64) + 60000
		}
	}
	second["run_sequence"] = float64(61000)
	o.ProbeJSON, _ = json.Marshal(second)
	p.AtUptimeMs += 60000
	o.Sequence = 61000
	o.DeterministicEventJSON = eventFixture(p)
	o.ActionJournalJSON = journalFixture(p, 61000, 80900)
	if r, err := a.Apply(p, o, later); err != nil || r.Reason != "wear_interval" {
		t.Fatalf("wear interval failed: %+v %v", r, err)
	}
	state, err := store.Load(a.base.WeightsSHA256)
	if err != nil {
		t.Fatal(err)
	}
	state.DayStartUnix = now.UTC().Truncate(24 * time.Hour).Unix()
	state.WritesToday = 95
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	if state.CanWrite(now, false) || !state.CanWrite(now, true) {
		t.Fatal("rollback reserve not enforced")
	}
}

func TestShadowAdaptNegativeNeedsZeroLossAndTimeBounds(t *testing.T) {
	a, _, f := adaptFixture(t, 2, 2)
	p, o, now := adaptPair(t, f, false, time.Unix(400000, 0))
	// A single unanswered transmitted packet is unknown, never a healthy label.
	var doc map[string]any
	if err := json.Unmarshal(o.ProbeJSON, &doc); err != nil {
		t.Fatal(err)
	}
	samples := doc["samples"].([]any)
	delete(samples[40].(map[string]any), "reply_uptime_ms")
	doc["received"] = float64(199)
	doc["lost"] = float64(1)
	o.ProbeJSON, _ = json.Marshal(doc)
	if _, err := a.Apply(p, o, now); err == nil {
		t.Fatal("lossy probe trained healthy label")
	}
	p, o, now = adaptPair(t, f, false, time.Unix(400100, 0))
	p.UptimeErrorMs = 1000
	p.AtUptimeMs = 1900
	o.DeterministicEventJSON = eventFixture(p)
	if _, err := a.Apply(p, o, now); err == nil {
		t.Fatal("uncertain negative time boundary accepted")
	}
}

func TestSyntheticAdaptationCleanAndAdversarialHoldout(t *testing.T) {
	_, store, baseF := adaptFixture(t, 2, 2)
	base := &MLPV2{WeightsSHA256: [32]byte{7}}
	base.W1[0][0] = -256
	base.B1[0] = -110
	base.W2[0][0] = 256
	base.W3[2][0] = 256
	base.B3[0] = 30
	healthy, fade, moderate := baseF, baseF, baseF
	healthy[0] = -54
	fade[0] = -180
	moderate[0] = -125
	clean := []FrozenExample{{healthy, 0}, {healthy, 0}, {fade, 2}, {fade, 2}}
	adversarial := []FrozenExample{{moderate, 0}, {moderate, 0}, {moderate, 2}, {moderate, 2}}
	a, err := NewShadowAdapter(base, "kernel-boot-123", store, clean)
	if err != nil {
		t.Fatal(err)
	}
	accuracy := func(m *MLPV2, rows []FrozenExample) int {
		n := 0
		for _, r := range rows {
			if Argmax(m.Forward(r.Features)) == r.Class {
				n++
			}
		}
		return n
	}
	cleanBefore, advBefore := accuracy(a.Model(), clean), accuracy(a.Model(), adversarial)
	updates, refusals := 0, 0
	start := time.Unix(500000, 0)
	for i := 0; i < 10; i++ {
		p, o, now := adaptPair(t, moderate, true, start.Add(time.Duration(i)*16*time.Minute))
		offset := float64(i) * 16 * 60 * 1000
		p.Sequence = uint64(i + 1)
		p.AtUptimeMs += offset
		o.Sequence = uint64(1000 + offset)
		o.ProposalSequence = p.Sequence
		o.DeterministicEventJSON = eventFixture(p)
		var doc map[string]any
		if err := json.Unmarshal(o.ProbeJSON, &doc); err != nil {
			t.Fatal(err)
		}
		for _, item := range doc["samples"].([]any) {
			s := item.(map[string]any)
			s["sent_uptime_ms"] = s["sent_uptime_ms"].(float64) + offset
			if v, ok := s["reply_uptime_ms"]; ok {
				s["reply_uptime_ms"] = v.(float64) + offset
			}
		}
		doc["run_sequence"] = float64(o.Sequence)
		o.ProbeJSON, _ = json.Marshal(doc)
		o.ActionJournalJSON = journalFixture(p, float64(o.Sequence), float64(o.Sequence)+19900)
		if i%3 == 2 {
			p.SuspectedAttack = true
		}
		result, err := a.Apply(p, o, now)
		if p.SuspectedAttack {
			if err == nil {
				t.Fatal("adversarial pseudo-label accepted")
			}
			refusals++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if result.Updated {
			updates++
		}
	}
	cleanAfter, advAfter := accuracy(a.Model(), clean), accuracy(a.Model(), adversarial)
	if updates == 0 || refusals != 3 || cleanAfter < cleanBefore || advBefore != 2 || advAfter != 2 {
		t.Fatalf("synthetic holdout drift: updates=%d refusals=%d clean=%d→%d adversarial=%d→%d", updates, refusals, cleanBefore, cleanAfter, advBefore, advAfter)
	}
	t.Logf("synthetic_only updates=%d refused_suspected_attack=%d clean_holdout=%d/%d→%d/%d adversarial_indistinguishable=%d/%d→%d/%d", updates, refusals, cleanBefore, len(clean), cleanAfter, len(clean), advBefore, len(adversarial), advAfter, len(adversarial))
}

func TestShadowHoldoutChecksThirdClassAndPerClassPerformance(t *testing.T) {
	a, _, f := adaptFixture(t, 2, 2)
	base := MLPV2{}
	moreDegrading := base
	moreDegrading.B3[SeverityDegrading] = 5
	// Previously neither class-0 nor class-2 logits changed, so the
	// pooled binary loss treated this degradation-only regression as equal.
	if !holdoutRegressed(&base, &moreDegrading, a.holdout) {
		t.Fatal("lost healthy classifications to degrading")
	}
	// Equal numbers of identical, conflicting holdout rows. Fixing all
	// failing examples loses all healthy ones at the same binary hinge loss.
	for i := range a.holdout {
		a.holdout[i].Features = f
	}
	swap := base
	swap.B3[SeverityHealthy], swap.B3[SeverityFailing] = -2, 2
	if !holdoutRegressed(&base, &swap, a.holdout) {
		t.Fatal("outage improvement hid healthy-class regression")
	}
	if holdoutRegressed(&base, &base, a.holdout) {
		t.Fatal("unchanged scores regressed")
	}
}

func TestAdaptationRejectsUncertainLabelAndLateReply(t *testing.T) {
	a, _, f := adaptFixture(t, 2, 2)
	p, o, now := adaptPair(t, f, true, time.Unix(100000, 0))
	p.AtUptimeMs = 4995 // apparent 2,005ms lead, but the probe anchor error is 10ms
	o.DeterministicEventJSON = eventFixture(p)
	if _, err := a.Apply(p, o, now); err == nil {
		t.Fatal("probe anchor uncertainty ignored")
	}
	p, o, now = adaptPair(t, f, false, time.Unix(100000, 0))
	var doc map[string]any
	if err := json.Unmarshal(o.ProbeJSON, &doc); err != nil {
		t.Fatal(err)
	}
	row := doc["samples"].([]any)[10].(map[string]any)
	row["reply_uptime_ms"] = row["sent_uptime_ms"].(float64) + 1001
	o.ProbeJSON, _ = json.Marshal(doc)
	if _, err := a.Apply(p, o, now); err == nil {
		t.Fatal("late reply was counted as a successful traffic observation")
	}
}
