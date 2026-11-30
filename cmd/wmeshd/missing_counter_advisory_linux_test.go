package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
)

func trainedAdvisory(t *testing.T, boot uint64, seconds uint32) (*linkHealthTracker, nlwifi.Station, time.Time) {
	t.Helper()
	base := &predict.MLPV2{}
	base.B3[2] = 200
	h := &linkHealthTracker{learnCurrentRules: true, ruleBase: base}
	s := nlwifi.Station{MAC: [6]byte{2, 1, 2, 3, 4, 5}, SignalDBm: -46, TxBitrate100kbps: 24020, HaveSignal: true, HaveInactive: true, HaveTx: true, HaveTxRetries: true, HaveTxPackets: true, HaveTxFailed: true, HaveRxBytes: true, RxBytesBits: 32, AssocBootNS: boot, ConnectedSeconds: seconds}
	now := time.Unix(10000, 0)
	for i := 0; i < 12; i++ {
		now = now.Add(2 * time.Second)
		s.TxPackets += 20
		if seconds != 0 {
			s.ConnectedSeconds += 2
		}
		h.observeStationGeneration(1, s, nil, now, "sta0", 11)
	}
	return h, s, now
}

func TestMissingCounterAdvisoryIsBoundedAndReadOnly(t *testing.T) {
	h, s, now := trainedAdvisory(t, 1000000, 0)
	state := h.links[linkHealthKey{1, s.MAC}]
	head := state.student
	if head == nil || state.advisory.head != head {
		t.Fatal("missing trained head")
	}
	weights := *head
	frozen := *h.ruleBase
	trained := now
	s.HaveTxFailed = false
	s.TxFailed = 999999 // hidden getter value must never escape into features
	for rank := 1; rank <= 3; rank++ {
		now = now.Add(2 * time.Second)
		s.TxPackets += 20
		flags := h.observeStationGeneration(1, s, nil, now, "sta0", 11)
		out := state.advisory.result
		if flags != 0 || out == nil || state.student != nil || out.MissingSamples != uint8(rank) || out.AgeMS != int64(rank*2000) || state.v2Features[24] != 0 || state.v2Features[5] != 128 || state.v2Samples[7].TXFailed != 0 {
			t.Fatalf("rank %d: flags=%d snapshot=%+v", rank, flags, out)
		}
		if *head != weights || *h.ruleBase != frozen || out.Class != head.Predict(h.ruleBase, state.v2Features) {
			t.Fatal("advisory trained during missing counter or used different features")
		}
		status := agentStatusJSON(agentStatus{CurrentRuleShadow: h.currentRuleStatus(now)}, now, now, nil, nil, nil)
		if !json.Valid(status) || !bytes.Contains(status, []byte(`"advisory_missing_counter_fallback"`)) || bytes.Contains(status, []byte(`"teacher_class"`)) {
			t.Fatalf("advisory status %s", status)
		}
	}
	if len(h.currentRuleStatus(trained.Add(6*time.Second+time.Nanosecond))) != 0 {
		t.Fatal("expired status")
	}
	h.observeStationGeneration(1, s, nil, now.Add(time.Second), "sta0", 11)
	if state.advisory.result != nil || state.advisory.head != nil {
		t.Fatal("stale head survived fourth sample")
	}
	s.HaveTxFailed = true
	s.TxFailed = 0
	for i := 0; i < 8; i++ {
		now = now.Add(2 * time.Second)
		s.TxPackets += 20
		h.observeStationGeneration(1, s, nil, now, "sta0", 11)
		if i < 7 && state.student != nil {
			t.Fatal("teacher resumed before complete window")
		}
	}
	if state.student == head || state.student == nil || state.student.Stats.Examples != [3]uint64{1, 0, 0} {
		t.Fatal("teacher failed to restart cold")
	}
}

func TestMissingCounterAdvisoryVisibleFloorAndProvenance(t *testing.T) {
	raised := false
	for _, tc := range []struct {
		name   string
		change func(*nlwifi.Station)
		floor  uint8
		bits   uint8
	}{
		{"retry", func(s *nlwifi.Station) { s.TxRetries += 15 }, predict.SeverityDegrading, predict.RuleRetrySpike},
		{"signal_drop", func(s *nlwifi.Station) { s.SignalDBm = -62 }, predict.SeverityFailing, predict.RuleRSSIDrop},
		{"rate_collapse", func(s *nlwifi.Station) { s.TxBitrate100kbps = 1000 }, predict.SeverityDegrading, predict.RuleMCSCollapse},
		{"unconfirmed_silence", func(s *nlwifi.Station) { s.InactiveMs = 5000; s.HaveRxBytes = false }, predict.SeverityHealthy, 0},
		{"silence", func(s *nlwifi.Station) { s.InactiveMs = 5000 }, predict.SeverityFailing, predict.RuleSilence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, s, now := trainedAdvisory(t, 123456, 0)
			state := h.links[linkHealthKey{1, s.MAC}]
			s.HaveTxFailed = false
			s.TxFailed = ^uint32(0) // hidden getter must never justify an alarm
			s.TxPackets += 20
			tc.change(&s)
			if flags := h.observeStationGeneration(1, s, nil, now.Add(2*time.Second), "sta0", 11); flags != 0 {
				t.Fatalf("live flags %d", flags)
			}
			out := state.advisory.result
			if out == nil || out.VisibleSeverityFloor != tc.floor || out.VisibleRuleBits != tc.bits || out.Class != max(out.RawStudentClass, tc.floor) || out.Class < tc.floor || state.v2Samples[7].TXFailed != 0 {
				t.Fatalf("advice=%+v", out)
			}
			raised = raised || out.Class > out.RawStudentClass
			status := agentStatusJSON(agentStatus{CurrentRuleShadow: h.currentRuleStatus(now.Add(2 * time.Second))}, now, now, nil, nil, nil)
			if !bytes.Contains(status, []byte(`"visible_rule_bits"`)) || !bytes.Contains(status, []byte(`"raw_student_class"`)) {
				t.Fatalf("missing provenance: %s", status)
			}
		})
	}
	if !raised {
		t.Fatal("no visible condition raised the raw student class")
	}
}

func TestMissingCounterAdvisoryRefusals(t *testing.T) {
	for _, name := range []string{"ifindex", "iface", "peer", "rejoined", "age", "counter_reset", "retry_absent", "no_signal", "other_rate_absent", "no_association_proof", "gaps_exhausted", "explicit_missing_peer", "clock_reversed", "peer_idle", "duplicate_tick", "ifindex_zero", "disabled"} {
		t.Run(name, func(t *testing.T) {
			h, s, now := trainedAdvisory(t, 1234, 0)
			key := linkHealthKey{1, s.MAC}
			s.HaveTxFailed = false
			nameIF, idx := "sta0", 11
			delta := 2 * time.Second
			switch name {
			case "ifindex":
				idx++
			case "iface":
				nameIF = "sta1"
			case "peer":
				s.MAC[5]++
			case "rejoined":
				s.AssocBootNS++
			case "age":
				delta = 6*time.Second + time.Nanosecond
			case "counter_reset":
				s.TxPackets = 1
			case "retry_absent":
				s.HaveTxRetries = false
			case "no_signal":
				s.HaveSignal = false
			case "other_rate_absent":
				s.HaveTx = false
			case "no_association_proof":
				s.AssocBootNS = 0
			case "explicit_missing_peer":
				resetPredictSampleHistory(h)
			case "ifindex_zero":
				idx = 0
			case "peer_idle":
				s.InactiveMs = 6001
			case "duplicate_tick":
				h.observeStationGeneration(1, s, nil, now.Add(time.Second), nameIF, idx)
				delta = 1500 * time.Millisecond
			case "clock_reversed":
				delta = -time.Millisecond
			case "disabled":
				h.learnCurrentRules = false
			case "gaps_exhausted":
				for i := 0; i < 3; i++ {
					now = now.Add(time.Second)
					h.observeStationGeneration(1, s, nil, now, nameIF, idx)
				}
				delta = time.Second
			}
			if flags := h.observeStationGeneration(1, s, nil, now.Add(delta), nameIF, idx); flags != 0 {
				t.Fatalf("unexpected mesh flags %d", flags)
			}
			if st := h.links[linkHealthKey{1, s.MAC}]; st != nil && st.advisory.result != nil {
				t.Fatal("unexpected advisory", key)
			}
		})
	}
}

func TestMissingCounterAdvisoryConnectionAgeFallback(t *testing.T) {
	h, s, now := trainedAdvisory(t, 0, 100)
	state := h.links[linkHealthKey{1, s.MAC}]
	s.HaveTxFailed = false
	s.ConnectedSeconds += 2
	h.observeStationGeneration(1, s, nil, now.Add(2*time.Second), "sta0", 11)
	if state.advisory.result == nil {
		t.Fatal("continuous connected-time unavailable")
	}
	s.ConnectedSeconds = 1
	h.observeStationGeneration(1, s, nil, now.Add(4*time.Second), "sta0", 11)
	if state.advisory.result != nil {
		t.Fatal("association age rollback inherited head")
	}
}

func TestMissingCounterAdvisoryLeavesLiveFlagsUnchanged(t *testing.T) {
	// Both collectors emit V2 samples. Only one enables rule learning.
	enabled := &linkHealthTracker{learnCurrentRules: true, ruleBase: &predict.MLPV2{}}
	control := &linkHealthTracker{shadow: &predict.ModelBundle{Version: 2}}
	s := nlwifi.Station{MAC: [6]byte{2, 3}, AssocBootNS: 12000, SignalDBm: -82,
		TxBitrate100kbps: 10000, HaveSignal: true, HaveInactive: true, HaveTx: true, HaveTxPackets: true,
		HaveTxRetries: true}
	now := time.Unix(3000, 0)
	var sawLiveAlarm, sawAdvice bool
	for n := 0; n < 40; n++ {
		s.HaveTxFailed = n < 15 || n > 17
		s.TxPackets += 80
		s.TxFailed += 40
		s.TxRetries += 150
		now = now.Add(2 * time.Second)
		flags := enabled.observeStationGeneration(0, s, nil, now, "sta0", 22)
		if plain := control.observeStationGeneration(0, s, nil, now, "sta0", 22); flags != plain {
			t.Fatalf("sample %d: shadow changed live flags from %d to %d", n, plain, flags)
		}
		sawLiveAlarm = sawLiveAlarm || flags != 0
		advice := enabled.links[linkHealthKey{0, s.MAC}].advisory.result
		raw, err := json.Marshal(predictSampleRow{Advisory: advice})
		if err != nil {
			t.Fatal(err)
		}
		var sample map[string]json.RawMessage
		if err := json.Unmarshal(raw, &sample); err != nil {
			t.Fatal(err)
		}
		if got := sample["advisory_missing_counter_fallback"] != nil; got != !s.HaveTxFailed {
			t.Fatalf("sample %d: unexpected sampler advisory %s", n, raw)
		}
		sawAdvice = sawAdvice || advice != nil
	}
	if !sawLiveAlarm || !sawAdvice {
		t.Fatalf("live alarm=%v advisory=%v", sawLiveAlarm, sawAdvice)
	}
}

func TestMissingCounterAdvisoryUsesVerifiedRXAgainstStaleInactivity(t *testing.T) {
	h, s, now := trainedAdvisory(t, 1000000, 0)
	s.HaveRxBytes, s.RxBytesBits, s.RxBytes = true, 32, 1000
	now = now.Add(2 * time.Second)
	h.observeStationGeneration(1, s, nil, now, "sta0", 11)
	s.HaveTxFailed, s.InactiveMs, s.RxBytes = false, 300000, 1100
	now = now.Add(2 * time.Second)
	h.observeStationGeneration(1, s, nil, now, "sta0", 11)
	state := h.links[linkHealthKey{radio: 1, peer: s.MAC}]
	if state.advisory.result == nil {
		t.Fatal("ignored fresh peer RX because the QSDK inactivity counter was stale")
	}
	h.observeStationGeneration(1, s, nil, now.Add(2*time.Second), "sta0", 11)
	if state.advisory.result != nil {
		t.Fatal("reused old reception to override another stale-inactivity reading")
	}
}

func TestMissingAgeBoundsAndStudentRewarm(t *testing.T) {
	h, s, now := trainedAdvisory(t, 1000000, 0)
	key := linkHealthKey{radio: 1, peer: s.MAC}
	var trace bytes.Buffer
	h.shadowTrace = &trace
	model := &predict.MLPV2{}
	model.W1[0][10], model.W2[0][0], model.W3[2][0] = 256, 256, 256
	model.B3[0] = 128 // Healthy at zero age and failing at the other endpoint.
	h.shadowModel = model
	s.HaveInactive = false
	s.InactiveMs = 9000 // An unavailable attribute must not leak into any score or rule.
	step := func() {
		now = now.Add(2 * time.Second)
		trace.Reset()
		h.observeStationGeneration(1, s, nil, now, "sta0", 11)
	}
	step()
	state := h.links[key]
	var partial struct {
		Version   int                       `json:"trace_version"`
		Score     bool                      `json:"score_available"`
		Bounds    *predict.InactivityBounds `json:"missing_inactivity"`
		Features  json.RawMessage           `json:"features_q8_8"`
		Predicted *uint8                    `json:"predicted_class"`
	}
	if err := json.Unmarshal(trace.Bytes(), &partial); err != nil {
		t.Fatal(err)
	}
	if partial.Version != 4 || partial.Score || partial.Predicted != nil || partial.Features != nil || partial.Bounds == nil ||
		partial.Bounds.CertifiedClass != nil || partial.Bounds.Lower == nil || partial.Bounds.Lower[2] != 0 || partial.Bounds.Upper[2] != 256 {
		t.Fatalf("inactivity ambiguity lost: %s", trace.Bytes())
	}
	if state.student != nil || state.advisory.result != nil || state.lastRules.Triggered&predict.RuleSilence != 0 {
		t.Fatal("missing age leaked into teacher, advisory or current silence rule")
	}
	s.HaveInactive, s.InactiveMs = true, 0
	for i := 0; i < linkHealthWindow; i++ {
		step()
		if (state.student != nil) != (i == linkHealthWindow-1) {
			t.Fatalf("incorrect student rewarm on step %d", i+1)
		}
	}
	var point struct {
		Version   int    `json:"trace_version"`
		Score     bool   `json:"score_available"`
		Predicted *uint8 `json:"predicted_class"`
	}
	if err := json.Unmarshal(trace.Bytes(), &point); err != nil || point.Version != 3 || !point.Score || point.Predicted == nil || *point.Predicted != 0 {
		t.Fatalf("reported age zero failed: %s", trace.Bytes())
	}
	s.HaveInactive, s.HaveTxFailed = false, false
	step()
	if state.advisory.result != nil {
		t.Fatal("retained head guessed station inactivity")
	}
}
