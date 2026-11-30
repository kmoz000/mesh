//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
	"wantasticmesh/internal/wmproto"
)

// linkHealthTracker keeps a short, bounded history for measured backhaul
// stations. A classifier verdict is telemetry only: it never restarts a link.
type linkHealthTracker struct {
	serviceScope      *serviceScope
	parentActions     *backhaul.ParentActionJournal
	model             *predict.MLP
	shadow            *predict.ModelBundle
	shadowModel       *predict.MLPV2
	learnCurrentRules bool
	ruleBase          *predict.MLPV2
	shadowTrace       io.Writer
	shadowRows        uint32
	evidenceTrace     io.Writer
	evidenceRows      uint64
	kernelBoot        string
	evidenceBinding   shadowEvidenceBinding
	links             map[linkHealthKey]*linkHealthState
}

type linkHealthKey struct {
	radio uint8
	peer  [6]byte
}

type linkHealthState struct {
	serviceProfileSamples uint8
	serviceIfindex        int
	advisory              advisoryState
	samples               []predict.Observation
	ruleRates             []uint32 // full-width TX rates, aligned with samples
	lastRules             predict.RuleResult
	v2Samples             []predict.ObservationV2
	v2Features            predict.FeaturesV2
	student               *predict.RuleStudent
	studentIface          string
	studentIfindex        int
	studentSamples        uint8
	model                 predict.Predictor
	last                  time.Time
	bad                   uint8
	good                  uint8
	candidate             uint8
	class                 uint8
	full                  uint8 // consecutive samples with all neural-model counters
}

const linkHealthWindow = 8
const maxV2ShadowRows = 10000

func (h *linkHealthTracker) observe(radio uint8, s nlwifi.Station, now time.Time) uint8 {
	return h.observeWithSurvey(radio, s, nil, now)
}

func (h *linkHealthTracker) observeWithSurvey(radio uint8, s nlwifi.Station, survey *nlwifi.Survey, now time.Time) uint8 {
	return h.observeOnInterface(radio, s, survey, now, "")
}

func (h *linkHealthTracker) observeOnInterface(radio uint8, s nlwifi.Station, survey *nlwifi.Survey, now time.Time, ifname string) uint8 {
	return h.observeStationGeneration(radio, s, survey, now, ifname, 0)
}

func (h *linkHealthTracker) observeStationGeneration(radio uint8, s nlwifi.Station, survey *nlwifi.Survey, now time.Time, ifname string, ifindex int) uint8 {
	var current nl80211.Interface
	if h.serviceScope != nil && h.serviceScope.unavailable == "" && s.MAC == h.serviceScope.peer && h.shadowTrace != nil {
		if interfaces, err := nl80211.Interfaces(); err == nil {
			for _, iface := range interfaces {
				if iface.Ifindex == ifindex {
					current = iface
					break
				}
			}
		}
	}
	return h.observeStationOnChannel(radio, s, survey, now, ifname, ifindex, current)
}

func (h *linkHealthTracker) observeStationOnChannel(radio uint8, s nlwifi.Station, survey *nlwifi.Survey, now time.Time, ifname string, ifindex int, channel nl80211.Interface) uint8 {
	// Invalid signal and missing packet counters cannot support the rules or
	// the learned model. They must not be interpreted as a zero RSSI or zero
	// failure rate. Duration and survey fields can be absent; the model remains
	// opt-in until it has been validated on the target firmware.
	rulesReady := s.HaveSignal && s.HaveTx && s.HaveTxPackets && s.HaveTxRetries && s.HaveTxFailed
	teacherReady := rulesReady && s.HaveInactive
	shadowActive := h.learnCurrentRules || h.shadowTrace != nil || h.evidenceTrace != nil || (h.shadow != nil && h.shadow.Version == 2)
	if !s.HaveSignal || (!rulesReady && !shadowActive) {
		if st := h.links[linkHealthKey{radio: radio, peer: s.MAC}]; st != nil {
			st.serviceProfileSamples = 0
			if s.HaveSignal {
				// Break the measured baseline when a rate or rule counter vanishes.
				st.samples = st.samples[:0]
				st.ruleRates = st.ruleRates[:0]
				st.lastRules = predict.RuleResult{}
				st.model.MaxTXRate = 0
				st.bad, st.good, st.candidate, st.class, st.full = 0, 0, 0, 0, 0
			}
			if h.learnCurrentRules {
				st.forgetRuleStudent()
			}
		}
		return 0
	}
	if h.links == nil {
		h.links = make(map[linkHealthKey]*linkHealthState)
	}
	for key, state := range h.links {
		if now.Sub(state.last) > 30*time.Second {
			delete(h.links, key)
		}
	}
	key := linkHealthKey{radio: radio, peer: s.MAC}
	state := h.links[key]
	if state == nil {
		if len(h.links) >= wmproto.MaxLinks {
			return 0
		}
		state = &linkHealthState{model: predict.Predictor{Model: h.model}}
		h.links[key] = state
	}
	stamp := associationStamp{s.AssocBootNS, s.ConnectedSeconds}
	elapsed := now.Sub(state.last)
	associationChanged := (stamp.available() || state.advisory.association.available()) && !stamp.continues(state.advisory.association, elapsed)
	if h.learnCurrentRules && (state.studentIface != ifname || state.studentIfindex != ifindex ||
		elapsed < 0 || elapsed > 10*time.Second || associationChanged) {
		state.forgetRuleStudent()
	}
	if elapsed < time.Second {
		// A skipped sample cannot justify reusing the previous advisory.
		if h.learnCurrentRules && (!teacherReady || state.advisory.rank > 0) {
			state.forgetRuleStudent()
		}
		if !rulesReady {
			return 0
		}
		return healthFlags(state.class)
	}
	if h.learnCurrentRules {
		state.advisory.result = nil
		state.advisory.association = stamp
		if !teacherReady {
			state.student = nil
			state.studentSamples = 0
		}
		state.studentIface, state.studentIfindex = ifname, ifindex
		if teacherReady && state.studentSamples < linkHealthWindow {
			state.studentSamples++
		}
	}
	// Reassociation resets counters and the learned bitrate baseline. Keep a
	// new history rather than treating the reset as a huge loss spike.
	if rulesReady && len(state.samples) != 0 && s.TxPackets < state.samples[len(state.samples)-1].TXPackets &&
		state.samples[len(state.samples)-1].TXPackets-s.TxPackets <= 1<<31 {
		state.samples = state.samples[:0]
		state.ruleRates = state.ruleRates[:0]
		state.lastRules = predict.RuleResult{}
		state.forgetRuleStudent()
		state.v2Samples = state.v2Samples[:0]
		state.model.MaxTXRate = 0
		state.bad, state.good, state.candidate, state.class, state.full = 0, 0, 0, 0, 0
	}
	obs := predict.Observation{
		DeltaMs: uint32(now.Sub(state.last) / time.Millisecond),
		RSSI:    s.SignalDBm, TXRateKbps: clampRate(s.TxBitrate100kbps),
		RXRateKbps: clampRate(s.RxBitrate100kbps), TXRetries: s.TxRetries,
		TXFailed: s.TxFailed, TXPackets: s.TxPackets, InactiveMs: s.InactiveMs,
		TXBytes: s.TxBytes, RXBytes: s.RxBytes,
		TXBytesBits: s.TxBytesBits, RXBytesBits: s.RxBytesBits,
		TXDurationUs: s.TxDurationUS, RXDurationUs: s.RxDurationUS,
	}
	if !s.HaveInactive {
		// An absent age supplies no evidence for the silence rule. Other measured
		// faults may still raise the live deterministic severity.
		obs.InactiveMs = 0
	}
	if survey != nil && survey.CompleteForModel() {
		obs.NoiseDBm = survey.NoiseDBm
		obs.BusyPct = uint8(survey.Utilization() * 255)
	}
	if rulesReady {
		state.samples = append(state.samples, obs)
		state.ruleRates = append(state.ruleRates, s.TxBitrate100kbps)
		if len(state.samples) > linkHealthWindow {
			copy(state.samples, state.samples[1:])
			state.samples = state.samples[:linkHealthWindow]
			copy(state.ruleRates, state.ruleRates[1:])
			state.ruleRates = state.ruleRates[:linkHealthWindow]
		}
	} else {
		// A missing rule counter invalidates the live V1 window. V2 still
		// records its explicit missingness for field collection.
		state.samples = state.samples[:0]
		state.ruleRates = state.ruleRates[:0]
		state.lastRules = predict.RuleResult{}
		state.model.Model = nil
		state.model.MaxTXRate = 0
		state.bad, state.good, state.candidate, state.class, state.full = 0, 0, 0, 0, 0
	}
	if shadowActive {
		v2 := predict.ObservationV2{
			Observation: obs, TXRate100Kbps: s.TxBitrate100kbps,
			RXRate100Kbps: s.RxBitrate100kbps,
			HasTXRate:     s.HaveTx, HasRXRate: s.HaveRx,
			HasTXDuration: s.HaveTxDuration, HasRXDuration: s.HaveRxDuration,
			HasSurvey:    survey != nil && survey.CompleteForModel(),
			HasTXPackets: s.HaveTxPackets, HasTXRetries: s.HaveTxRetries,
			HasTXFailed: s.HaveTxFailed, HasTXBytes: s.HaveTxBytes, HasRXBytes: s.HaveRxBytes,
		}
		if !s.HaveTxFailed {
			v2.TXFailed = 0
		}
		state.v2Samples = append(state.v2Samples, v2)
		if len(state.v2Samples) > linkHealthWindow {
			copy(state.v2Samples, state.v2Samples[1:])
			state.v2Samples = state.v2Samples[:linkHealthWindow]
		}
		state.v2Features = predict.ExtractV2(state.v2Samples)
		if h.learnCurrentRules {
			if !teacherReady {
				state.advisory.missing(s, h.ruleBase, state.v2Samples, state.v2Features, now)
			} else {
				// Returning telemetry always rewarms the supervised path.
				state.advisory.head = nil
				state.advisory.rank = 0
			}
			if !predict.V2WindowReady(state.v2Samples) {
				state.student = nil
				state.advisory.head = nil
			}
		}
		if h.shadowTrace != nil && h.shadowRows < maxV2ShadowRows {
			h.shadowRows++
			var presence uint16
			for i := 0; i < 10; i++ {
				if state.v2Features[17+i] != 0 {
					presence |= 1 << i
				}
			}
			// One bounded JSON line per accepted link sample, at most once per
			// second per link. Scores are uncalibrated shadow outputs only.
			version := uint16(3)
			point := &state.v2Features
			var bounds *predict.InactivityBounds
			if !s.HaveInactive {
				version, point = 4, nil
				value := predict.BoundInactivity(state.v2Features, nil)
				bounds = &value
			}
			var logits *[predict.OutputSize]int32
			var predicted *uint8
			scoreReason := "no_v2_model"
			modelSHA := ""
			if h.shadowModel != nil {
				modelSHA = fmt.Sprintf("%x", h.shadowModel.WeightsSHA256)
				scoreReason = "window_not_ready"
				ready := predict.V2WindowReady(state.v2Samples)
				if scope := h.serviceScope; scope != nil {
					reason := scope.reason(channel, radio, ifindex, ifname, s.MAC, presence)
					if reason != "" || state.serviceIfindex != ifindex || elapsed > 10*time.Second {
						state.serviceProfileSamples = 0
					}
					state.serviceIfindex = ifindex
					if reason == "" && state.serviceProfileSamples < linkHealthWindow {
						state.serviceProfileSamples++
					}
					if reason != "" {
						scoreReason = reason
						ready = false
					} else if state.serviceProfileSamples < linkHealthWindow {
						scoreReason = "service_profile_warmup"
						ready = false
					}
				}
				if ready && bounds != nil {
					*bounds = predict.BoundInactivity(state.v2Features, h.shadowModel)
					scoreReason = "station_inactivity_unreported"
				} else if ready {
					result := h.shadowModel.Forward(state.v2Features)
					class := predict.Argmax(result)
					logits, predicted = &result, &class
					scoreReason = ""
				}
			}
			purpose := ""
			if h.shadowModel != nil {
				purpose = "unprofiled_v2_shadow"
			}
			if h.serviceScope != nil {
				purpose = "service_congestion_advisory"
			}
			_ = json.NewEncoder(h.shadowTrace).Encode(struct {
				ModelPurpose   string                     `json:"model_purpose,omitempty"`
				Type           string                     `json:"type"`
				TraceVersion   uint16                     `json:"trace_version"`
				SchemaVersion  uint16                     `json:"schema_version"`
				SchemaHash     string                     `json:"schema_hash"`
				Sequence       uint32                     `json:"trace_sequence"`
				UnixMs         int64                      `json:"unix_ms"`
				Radio          uint8                      `json:"radio"`
				Peer           string                     `json:"peer"`
				Features       *predict.FeaturesV2        `json:"features_q8_8,omitempty"`
				InactiveBounds *predict.InactivityBounds  `json:"missing_inactivity,omitempty"`
				Presence       uint16                     `json:"presence_mask"`
				ModelSHA256    string                     `json:"model_sha256,omitempty"`
				ScoreAvailable bool                       `json:"score_available"`
				ScoreReason    string                     `json:"score_reason,omitempty"`
				Logits         *[predict.OutputSize]int32 `json:"logits_q8_8,omitempty"`
				Predicted      *uint8                     `json:"predicted_class,omitempty"`
			}{purpose, "predict_v2_shadow", version, 2, fmt.Sprintf("%x", predict.V2SchemaHash()), h.shadowRows, now.UnixMilli(), radio, fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", s.MAC[0], s.MAC[1], s.MAC[2], s.MAC[3], s.MAC[4], s.MAC[5]), point, bounds, presence, modelSHA, logits != nil, scoreReason, logits, predicted})
		}
	}
	state.last = now
	if !rulesReady {
		return 0
	}
	if fullModelCounters(s) {
		if state.full < linkHealthWindow {
			state.full++
		}
	} else {
		state.full = 0
	}
	// A single sample has no deltas; do not publish a prediction yet. The
	// neural model requires a complete 8-sample window for stable features.
	if len(state.samples) < 2 {
		return healthFlags(state.class)
	}
	state.model.Model = nil
	if len(state.samples) == linkHealthWindow && state.full == linkHealthWindow {
		state.model.Model = h.model
	}
	// The expected bitrate follows the most recent eight samples, so a
	// permanent channel-width change does not trigger MCS collapse forever.
	state.model.MaxTXRate = 0
	for _, sample := range state.samples {
		if sample.TXRateKbps > state.model.MaxTXRate {
			state.model.MaxTXRate = sample.TXRateKbps
		}
	}
	var maxRuleRate uint32
	for _, rate := range state.ruleRates {
		if rate > maxRuleRate {
			maxRuleRate = rate
		}
	}
	assessment := state.model.AssessMeasured(state.samples, s.TxBitrate100kbps, s.HaveTx, maxRuleRate)
	state.lastRules = assessment.Rules
	if h.learnCurrentRules && state.studentSamples == linkHealthWindow && h.ruleBase != nil && len(state.samples) == linkHealthWindow && predict.V2WindowReady(state.v2Samples) {
		if state.student == nil {
			state.student = new(predict.RuleStudent)
		}
		state.student.Observe(h.ruleBase, state.v2Features, assessment.Rules.Severity)
		if s.SignalDBm < 0 && s.TxBitrate100kbps > 0 && ifindex > 0 && ifname != "" && s.MAC != ([6]byte{}) && s.MAC[0]&1 == 0 && stamp.available() {
			// The supervised pointer is detached on the first missing row.
			// Its retained head is used exclusively through Predict there.
			state.advisory.head = state.student
			state.advisory.trained = now
		}
	}
	if h.evidenceTrace != nil && teacherReady && len(state.samples) == linkHealthWindow &&
		predict.V2WindowReady(state.v2Samples) {
		h.emitShadowEvidence(radio, s.MAC, ifname, now, state, assessment.Rules)
	}
	if assessment.Class == predict.SeverityHealthy {
		state.bad = 0
		state.candidate = 0
		if state.good < 3 {
			state.good++
		}
		if state.good == 3 {
			state.class = predict.SeverityHealthy
		}
	} else {
		state.good = 0
		if state.candidate != assessment.Class {
			state.candidate = assessment.Class
			state.bad = 0
		}
		if state.bad < 2 {
			state.bad++
		}
		if state.bad == 2 {
			state.class = assessment.Class
		}
	}
	return healthFlags(state.class)
}

func fullModelCounters(s nlwifi.Station) bool {
	return s.HaveInactive && s.HaveSignal && s.HaveTx && s.HaveTxPackets && s.HaveTxRetries &&
		s.HaveTxFailed && s.HaveRx && s.HaveTxBytes && s.HaveRxBytes &&
		s.HaveTxDuration && s.HaveRxDuration
}

func clampRate(v uint32) uint16 {
	if v > 0xffff {
		return 0xffff
	}
	return uint16(v)
}

func healthFlags(class uint8) uint8 {
	switch class {
	case predict.SeverityFailing:
		return wmproto.LinkAnomaly | wmproto.LinkDegrading
	case predict.SeverityDegrading:
		return wmproto.LinkDegrading
	default:
		return 0
	}
}

func (h *linkHealthTracker) currentRuleStatus(now time.Time) []currentRuleLinkStatus {
	if !h.learnCurrentRules {
		return nil
	}
	links := make([]currentRuleLinkStatus, 0, len(h.links))
	for key, s := range h.links {
		if a := s.advisory.result; a != nil && !now.Before(s.last) && now.Sub(s.advisory.trained) <= advisoryMaxAge {
			links = append(links, currentRuleLinkStatus{radio: key.radio, peer: key.peer, iface: s.studentIface, at: s.last, advisory: a})
		} else if s.student != nil && now.Sub(s.last) <= 10*time.Second {
			links = append(links, currentRuleLinkStatus{radio: key.radio, peer: key.peer, iface: s.studentIface, at: s.last, stats: s.student.Stats})
		}
	}
	sort.Slice(links, func(i, j int) bool {
		if links[i].radio != links[j].radio {
			return links[i].radio < links[j].radio
		}
		return string(links[i].peer[:]) < string(links[j].peer[:])
	})
	return links
}
