//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
	"wantasticmesh/internal/wmproto"
)

func TestLinkHealthHysteresisAndMissingTelemetry(t *testing.T) {
	h := &linkHealthTracker{}
	now := time.Unix(100, 0)
	s := nlwifi.Station{
		MAC: [6]byte{1, 2, 3, 4, 5, 6}, SignalDBm: -80,
		TxBitrate100kbps: 10000, HaveSignal: true, HaveTx: true,
		HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true,
	}
	if flags := h.observe(2, s, now); flags != 0 {
		t.Fatalf("first sample flags = %x", flags)
	}
	// A second call within the same tick must not manufacture a second
	// independent observation from the same cumulative counters.
	if flags := h.observe(2, s, now.Add(100*time.Millisecond)); flags != 0 {
		t.Fatalf("duplicate sample flags = %x", flags)
	}
	s.TxPackets = 20
	if flags := h.observe(2, s, now.Add(time.Second)); flags != 0 {
		t.Fatalf("one bad assessment flags = %x", flags)
	}
	s.TxPackets = 40
	if flags := h.observe(2, s, now.Add(2*time.Second)); flags != wmproto.LinkDegrading {
		t.Fatalf("sustained weak RSSI flags = %x", flags)
	}
	s.HaveSignal = false
	if flags := h.observe(2, s, now.Add(3*time.Second)); flags != 0 {
		t.Fatalf("unknown signal flags = %x", flags)
	}
	s.HaveSignal = true
	s.SignalDBm = -50
	for i := 4; i <= 6; i++ {
		s.TxPackets += 20
		flags := h.observe(2, s, now.Add(time.Duration(i)*time.Second))
		if i < 6 && flags != wmproto.LinkDegrading {
			t.Fatalf("recovery sample %d flags = %x", i, flags)
		}
		if i == 6 && flags != 0 {
			t.Fatalf("recovered flags = %x", flags)
		}
	}
}

func TestLinkHealthResetsOnReassociation(t *testing.T) {
	h := &linkHealthTracker{}
	now := time.Unix(200, 0)
	s := nlwifi.Station{MAC: [6]byte{1}, SignalDBm: -50,
		TxBitrate100kbps: 10000, TxPackets: 1000, HaveSignal: true,
		HaveTx: true, HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true}
	h.observe(1, s, now)
	s.TxPackets = 1
	h.observe(1, s, now.Add(time.Second))
	state := h.links[linkHealthKey{radio: 1, peer: s.MAC}]
	if len(state.samples) != 1 || state.model.MaxTXRate != 0 {
		t.Fatalf("counter reset kept stale state: samples=%d max=%d", len(state.samples), state.model.MaxTXRate)
	}
}

func TestLinkHealthFullWidthRateCollapseAndMissingRate(t *testing.T) {
	h := &linkHealthTracker{}
	now := time.Unix(230, 0)
	s := nlwifi.Station{MAC: [6]byte{2}, SignalDBm: -50,
		TxBitrate100kbps: 120000, HaveSignal: true, HaveTx: true,
		HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true}
	h.observe(1, s, now)
	s.TxPackets = 20
	s.TxBitrate100kbps = 20000
	h.observe(1, s, now.Add(time.Second))
	state := h.links[linkHealthKey{radio: 1, peer: s.MAC}]
	if state.lastRules.Triggered&predict.RuleMCSCollapse == 0 || state.samples[0].TXRateKbps != 65535 ||
		len(state.ruleRates) != 2 || state.ruleRates[0] != 120000 {
		t.Fatalf("live full-width collapse or V1 compatibility failed: rules=%+v samples=%+v rates=%v",
			state.lastRules, state.samples, state.ruleRates)
	}
	s.HaveTx = false
	s.TxBitrate100kbps = 0
	h.observe(1, s, now.Add(2*time.Second))
	if len(state.samples) != 0 || len(state.ruleRates) != 0 || state.lastRules.Triggered != 0 {
		t.Fatalf("missing rate retained a deterministic window: samples=%d rates=%d rules=%+v",
			len(state.samples), len(state.ruleRates), state.lastRules)
	}
	s.HaveTx = true
	s.TxPackets = 40
	s.TxBitrate100kbps = 20000
	h.observe(1, s, now.Add(3*time.Second))
	if state.lastRules.Triggered&predict.RuleMCSCollapse != 0 || len(state.ruleRates) != 1 {
		t.Fatalf("returning rate used stale maximum: rules=%+v rates=%v", state.lastRules, state.ruleRates)
	}
}

func TestLinkHealthUsesValidSurveyWithoutInventingMissingData(t *testing.T) {
	h := &linkHealthTracker{}
	s := nlwifi.Station{MAC: [6]byte{2}, SignalDBm: -45,
		TxBitrate100kbps: 10000, HaveSignal: true, HaveTx: true,
		HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true}
	now := time.Unix(250, 0)
	h.observeWithSurvey(1, s, &nlwifi.Survey{FreqMHz: 6595, NoiseDBm: -94, ActiveMs: 100, BusyMs: 20,
		HaveFreq: true, HaveNoise: true, HaveTime: true, HaveBusy: true}, now)
	state := h.links[linkHealthKey{radio: 1, peer: s.MAC}]
	if got := state.samples[0]; got.NoiseDBm != -94 || got.BusyPct != 51 {
		t.Fatalf("valid survey was not copied: %+v", got)
	}
	s.TxPackets = 20
	h.observeWithSurvey(1, s, &nlwifi.Survey{FreqMHz: 6595, NoiseDBm: -94}, now.Add(time.Second))
	if got := state.samples[1]; got.NoiseDBm != 0 || got.BusyPct != 0 {
		t.Fatalf("missing survey was treated as measured: %+v", got)
	}
}

func TestLinkHealthModelNeedsFullTelemetryWindow(t *testing.T) {
	model := &predict.MLP{}
	model.B3[2] = 256 // always predicts failing when consulted
	h := &linkHealthTracker{model: model}
	now := time.Unix(300, 0)
	s := nlwifi.Station{MAC: [6]byte{9}, SignalDBm: -45,
		TxBitrate100kbps: 10000, RxBitrate100kbps: 10000,
		HaveSignal: true, HaveInactive: true, HaveTx: true, HaveRx: true,
		HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true,
		HaveTxBytes: true, HaveRxBytes: true, HaveTxDuration: true, HaveRxDuration: true}
	for i := 0; i < 8; i++ {
		if i == 3 {
			s.HaveRxDuration = false
		} else {
			s.HaveRxDuration = true
		}
		s.TxPackets += 20
		if flags := h.observe(1, s, now.Add(time.Duration(i)*time.Second)); flags != 0 {
			t.Fatalf("incomplete window at sample %d produced %x", i, flags)
		}
	}
	for i := 8; i <= 12; i++ {
		s.TxPackets += 20
		flags := h.observe(1, s, now.Add(time.Duration(i)*time.Second))
		if i < 12 && flags != 0 {
			t.Fatalf("model activated early at sample %d: %x", i, flags)
		}
		if i == 12 && flags != wmproto.LinkAnomaly|wmproto.LinkDegrading {
			t.Fatalf("model did not activate after full window: %x", flags)
		}
	}
}

func TestLinkHealthV2ShadowKeepsWideRatesAndMissingDuration(t *testing.T) {
	var trace bytes.Buffer
	h := &linkHealthTracker{shadowTrace: &trace}
	s := nlwifi.Station{MAC: [6]byte{7}, SignalDBm: -45,
		TxBitrate100kbps: 64000, RxBitrate100kbps: 48000,
		HaveSignal: true, HaveInactive: true, HaveTx: true, HaveRx: true,
		HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true}
	h.observe(1, s, time.Unix(400, 0))
	state := h.links[linkHealthKey{radio: 1, peer: s.MAC}]
	if state == nil || len(state.v2Samples) != 1 {
		t.Fatal("v2 shadow sample absent")
	}
	if got := state.v2Features; got[7] != 127 || got[9] != 123 || got[19] != 0 || got[20] != 0 || got[13] != 128 || got[14] != 128 {
		t.Fatalf("wide rates or missing-duration mask lost: %v", got)
	}
	var record struct {
		Type           string             `json:"type"`
		TraceVersion   uint16             `json:"trace_version"`
		SchemaHash     string             `json:"schema_hash"`
		Features       predict.FeaturesV2 `json:"features_q8_8"`
		Presence       uint16             `json:"presence_mask"`
		ScoreAvailable bool               `json:"score_available"`
		ScoreReason    string             `json:"score_reason"`
	}
	if err := json.Unmarshal(trace.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.Type != "predict_v2_shadow" || record.TraceVersion != 3 || len(record.SchemaHash) != 64 || record.Features != state.v2Features || record.Presence != 3 || record.ScoreAvailable || record.ScoreReason != "no_v2_model" {
		t.Fatalf("bad shadow trace: %+v", record)
	}
	before := trace.Len()
	h.observe(1, s, time.Unix(400, 0).Add(100*time.Millisecond))
	if trace.Len() != before {
		t.Fatal("duplicate sample emitted extra shadow trace")
	}
	if state.model.Model != nil || state.class != 0 {
		t.Fatal("shadow model entered live classification")
	}
	h.shadowRows = maxV2ShadowRows
	h.observe(1, s, time.Unix(402, 0))
	if trace.Len() != before {
		t.Fatal("shadow trace exceeded process row cap")
	}
}

func TestV2ShadowScoreNeverChangesLiveFlags(t *testing.T) {
	// A deliberately unqualified fixture always proposes class 2. The live
	// deterministic rule path must remain healthy throughout this replay.
	raw := make([]byte, (16*predict.V2InputSize+16+8*16+8+3*8+3)*2)
	raw[len(raw)-2] = 0 // class 2 bias = 256 in little endian
	raw[len(raw)-1] = 1
	bundleBytes, err := predict.BundleWeightsV2(raw)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := predict.ParseModelBundle(bundleBytes)
	if err != nil {
		t.Fatal(err)
	}
	m, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		t.Fatal(err)
	}
	var trace bytes.Buffer
	h := &linkHealthTracker{shadow: bundle, shadowModel: m, shadowTrace: &trace}
	s := nlwifi.Station{MAC: [6]byte{9}, SignalDBm: -45, TxBitrate100kbps: 64000, RxBitrate100kbps: 48000,
		HaveSignal: true, HaveInactive: true, HaveTx: true, HaveRx: true, HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true,
		HaveTxBytes: true, HaveRxBytes: true, TxPackets: 100, TxBytesBits: 32, RxBytesBits: 32}
	for i := 0; i < 9; i++ {
		s.TxPackets += 20
		s.TxBytes += 2000
		s.RxBytes += 2000
		if flags := h.observe(1, s, time.Unix(800+int64(i)*2, 0)); flags != 0 {
			t.Fatalf("shadow score changed live flags at %d: %x", i, flags)
		}
	}
	rows := bytes.Split(bytes.TrimSpace(trace.Bytes()), []byte("\n"))
	if len(rows) != 9 {
		t.Fatalf("trace rows=%d", len(rows))
	}
	var first, last struct {
		TraceVersion   uint16 `json:"trace_version"`
		ScoreAvailable bool   `json:"score_available"`
		ScoreReason    string `json:"score_reason"`
		Predicted      *uint8 `json:"predicted_class"`
		ModelSHA       string `json:"model_sha256"`
		Sequence       uint32 `json:"trace_sequence"`
	}
	if err := json.Unmarshal(rows[0], &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rows[8], &last); err != nil {
		t.Fatal(err)
	}
	if first.ScoreAvailable || first.ScoreReason != "window_not_ready" || last.TraceVersion != 3 || !last.ScoreAvailable || last.Predicted == nil || *last.Predicted != 2 || last.Sequence != 9 || len(last.ModelSHA) != 64 {
		t.Fatalf("shadow trace first=%+v last=%+v", first, last)
	}
}

func TestLinkHealthShadowCapturesMissingRuleCounters(t *testing.T) {
	var trace bytes.Buffer
	h := &linkHealthTracker{shadowTrace: &trace}
	s := nlwifi.Station{MAC: [6]byte{8}, SignalDBm: -50,
		TxBitrate100kbps: 120000, HaveSignal: true, HaveTx: true,
		TxPackets: 100, HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true}
	now := time.Unix(500, 0)
	h.observe(1, s, now)
	s.TxPackets = 120
	s.HaveTxRetries = false
	if got := h.observe(1, s, now.Add(time.Second)); got != 0 {
		t.Fatalf("missing rules counter set live flags %x", got)
	}
	state := h.links[linkHealthKey{radio: 1, peer: s.MAC}]
	if state == nil || len(state.samples) != 0 || len(state.v2Samples) != 2 {
		t.Fatalf("missing counter not captured or V1 not reset: %+v", state)
	}
	if state.v2Features[4] != 128 || state.v2Features[23] != 0 || state.v2Features[5] != 0 {
		t.Fatalf("missing retry not masked: %v", state.v2Features)
	}
	if got := bytes.Count(trace.Bytes(), []byte("predict_v2_shadow")); got != 2 {
		t.Fatalf("trace lines = %d", got)
	}
	s.HaveTxRetries = true
	s.TxPackets = 140
	h.observe(1, s, now.Add(2*time.Second))
	if len(state.samples) != 1 || state.v2Features[4] != 128 {
		t.Fatalf("recovery borrowed missing interval: samples=%d features=%v", len(state.samples), state.v2Features)
	}
}

func TestCurrentRuleStudentUsesLiveRulesAndIsolatesNetdevGeneration(t *testing.T) {
	base := &predict.MLPV2{}
	base.B3[2] = 200
	h := linkHealthTracker{learnCurrentRules: true, ruleBase: base}
	control := linkHealthTracker{}
	now := time.Now()
	s := nlwifi.Station{MAC: [6]byte{2, 1, 2, 3, 4, 5}, SignalDBm: -45, TxBitrate100kbps: 10000, HaveSignal: true, HaveInactive: true, HaveTx: true, HaveTxPackets: true, HaveTxRetries: true, HaveTxFailed: true}
	for i := 0; i < 12; i++ {
		s.TxPackets += 20
		at := now.Add(time.Duration(i) * time.Second)
		got := h.observeStationGeneration(1, s, nil, at, "sta0", 4)
		want := control.observeStationGeneration(1, s, nil, at, "sta0", 4)
		if got != want || got != 0 {
			t.Fatal("shadow learning changed live flags")
		}
	}
	r := h.currentRuleStatus(now.Add(11 * time.Second))
	if len(r) != 1 || r[0].stats.Examples[0] != 5 || r[0].stats.FrozenErrors[0] != 5 || r[0].stats.StudentErrors[0] >= 5 {
		t.Fatalf("rules not learned: %+v", r)
	}
	raw := agentStatusJSON(agentStatus{CurrentRuleShadow: r}, now, now, nil, nil, nil)
	if !json.Valid(raw) || !bytes.Contains(raw, []byte("preupdate_student_errors")) {
		t.Fatal(string(raw))
	}
	s.TxPackets += 20
	h.observeStationGeneration(1, s, nil, now.Add(12*time.Second), "sta0", 9)
	if len(h.currentRuleStatus(now.Add(12*time.Second))) != 0 {
		t.Fatal("netdev generation inherited learned weights")
	}
	for i := 13; i < 20; i++ {
		s.TxPackets += 20
		h.observeStationGeneration(1, s, nil, now.Add(time.Duration(i)*time.Second), "sta0", 9)
	}
	r = h.currentRuleStatus(now.Add(19 * time.Second))
	if len(r) != 1 || r[0].stats.Examples[0] != 1 || r[0].stats.StudentErrors[0] != 1 {
		t.Fatal("replacement netdev did not cold start")
	}
	s.HaveTxFailed = false
	h.observeStationGeneration(1, s, nil, now.Add(20*time.Second), "sta0", 9)
	if len(h.currentRuleStatus(now.Add(20*time.Second))) != 0 {
		t.Fatal("missing live teacher retained stale output")
	}
}
