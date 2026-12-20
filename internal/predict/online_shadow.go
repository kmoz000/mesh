package predict

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
)

const (
	adaptStep         = 2  // Q8.8 output-head movement per verified example
	adaptDriftCap     = 32 // maximum distance from the frozen base per parameter
	adaptMinCommit    = 15 * time.Minute
	adaptOutcomeFresh = 30 * time.Second
)

// ShadowProposal is a local feature snapshot and deterministic assessment.
// GPS is provenance only; it is never an outage or attack training label.
type ShadowProposal struct {
	BootID                      string
	LinkID                      string
	Radio                       uint8
	PeerMAC                     string
	Interface                   string
	Source                      string
	Target                      string
	Sequence                    uint64
	AtUptimeMs                  float64
	UptimeErrorMs               float64
	Features                    FeaturesV2
	DeterministicSeverity       uint8
	DeterministicHighConfidence bool
	GPSAvailable                bool
	SuspectedAttack             bool
	ModelInfluenced             bool
	InjectedFault               bool
}

// IndependentOutcome is measured on the same router and bound source/device.
// A natural positive requires three consecutive unanswered transmitted probes
// starting 2–10 seconds after the proposal; a negative needs 12 seconds of
// continuous future coverage. Neither a GPS outage nor RF suspicion suffices.
type IndependentOutcome struct {
	BootID                     string
	LinkID                     string
	Radio                      uint8
	PeerMAC                    string
	Interface                  string
	Source                     string
	Target                     string
	Sequence                   uint64
	ProposalSequence           uint64
	ProbeJSON                  []byte
	DeterministicEventJSON     []byte
	ActionJournalJSON          []byte
	NaturalObservationAttested bool
}

type FrozenExample struct {
	Features FeaturesV2
	Class    uint8
}

type AdaptResult struct {
	Updated bool
	Reason  string
	Version uint64
}

// ShadowAdapter changes only the V2 output head in a bounded, persisted
// shadow copy. It has no dependency on the live link-health controller.
type ShadowAdapter struct {
	base    *MLPV2
	model   MLPV2
	boot    string
	store   *AdaptStore
	state   AdaptState
	holdout []FrozenExample
}

func NewShadowAdapter(base *MLPV2, boot string, store *AdaptStore, holdout []FrozenExample) (*ShadowAdapter, error) {
	if base == nil || len(boot) < 8 || store == nil || len(holdout) < 4 {
		return nil, errors.New("predict: shadow adapter requires base, boot, durable store and frozen holdout")
	}
	counts := [3]int{}
	for _, x := range holdout {
		if x.Class != 0 && x.Class != 2 {
			return nil, errors.New("predict: frozen holdout class must be healthy or outage")
		}
		if err := validateAdaptFeatures(x.Features); err != nil {
			return nil, err
		}
		counts[x.Class]++
	}
	if counts[0] < 2 || counts[2] < 2 {
		return nil, errors.New("predict: frozen holdout needs both classes")
	}
	state, err := store.Load(base.WeightsSHA256)
	if err != nil {
		return nil, err
	}
	a := &ShadowAdapter{base: base, boot: boot, store: store, state: state, holdout: append([]FrozenExample(nil), holdout...)}
	if err := a.rebuild(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *ShadowAdapter) Model() *MLPV2   { copy := a.model; return &copy }
func (a *ShadowAdapter) Version() uint64 { return a.state.UpdateCount }

func validateAdaptFeatures(f FeaturesV2) error {
	for i := 17; i < V2InputSize; i++ {
		if f[i] != 0 && f[i] != 256 {
			return fmt.Errorf("predict: invalid presence channel %d", i)
		}
	}
	if f[17] != 256 || f[22] != 256 || f[23] != 256 || f[24] != 256 {
		return errors.New("predict: high-confidence counters or TX rate missing")
	}
	for _, pair := range [][2]int{{18, 9}, {19, 13}, {20, 14}, {21, 15}, {21, 16}, {25, 11}, {26, 12}} {
		if f[pair[0]] == 0 && f[pair[1]] != 128 {
			return errors.New("predict: missing measurement has non-neutral value")
		}
	}
	if f[6] != 128 {
		return errors.New("predict: RX retry unavailable channel not neutral")
	}
	return nil
}

func (a *ShadowAdapter) verify(p ShadowProposal, o IndependentOutcome, now time.Time) (uint8, verifiedProbe, error) {
	if p.BootID != a.boot || o.BootID != a.boot || p.LinkID == "" || p.LinkID != o.LinkID || p.Radio != o.Radio || p.PeerMAC == "" || p.PeerMAC != o.PeerMAC || p.Interface == "" || p.Interface != o.Interface || p.Source == "" || p.Source != o.Source || p.Target == "" || p.Target != o.Target || p.Sequence == 0 || o.ProposalSequence != p.Sequence || o.Sequence == 0 {
		return 0, verifiedProbe{}, errors.New("predict: boot, radio, peer, source, device or proposal mismatch")
	}
	if p.AtUptimeMs < 0 || p.UptimeErrorMs < 0 || p.UptimeErrorMs > 1000 {
		return 0, verifiedProbe{}, errors.New("predict: invalid proposal uptime bound")
	}
	if a.state.LastOutcomeBoot == o.BootID && o.Sequence <= a.state.LastOutcomeSequence {
		return 0, verifiedProbe{}, errors.New("predict: replayed outcome sequence")
	}
	if !p.DeterministicHighConfidence || p.ModelInfluenced || p.InjectedFault || p.SuspectedAttack {
		return 0, verifiedProbe{}, errors.New("predict: untrusted, adversarial or model-influenced pseudo-label")
	}
	probe, err := verifyProbe(o.ProbeJSON, p)
	if err != nil {
		return 0, verifiedProbe{}, err
	}
	if a.state.LastProbeSHA256 == probe.SHA256 {
		return 0, verifiedProbe{}, errors.New("predict: duplicate probe digest")
	}
	if now.Before(probe.EndUTC) || now.Sub(probe.EndUTC) > adaptOutcomeFresh {
		return 0, verifiedProbe{}, errors.New("predict: outcome not fresh and complete")
	}
	if _, err := verifyDeterministicEvent(o.DeterministicEventJSON, p); err != nil {
		return 0, verifiedProbe{}, err
	}
	if o.Sequence != probe.RunSequence {
		return 0, verifiedProbe{}, errors.New("predict: outcome sequence differs from probe kernel-uptime run sequence")
	}
	if _, err := verifyActionJournal(o.ActionJournalJSON, p, probe); err != nil {
		return 0, verifiedProbe{}, err
	}
	if err := validateAdaptFeatures(p.Features); err != nil {
		return 0, verifiedProbe{}, err
	}
	errorMs := p.UptimeErrorMs + probe.AnchorErrorMs
	if probe.StartMs > p.AtUptimeMs-errorMs {
		return 0, verifiedProbe{}, errors.New("predict: probe began after proposal coverage")
	}
	if probe.Outage {
		if !o.NaturalObservationAttested || p.DeterministicSeverity != SeverityFailing || probe.OutageMs < p.AtUptimeMs+2000+errorMs || probe.OutageMs > p.AtUptimeMs+10000-errorMs || probe.EndMs < probe.OutageMs+300 {
			return 0, verifiedProbe{}, errors.New("predict: positive lacks natural corroborated lead window")
		}
		return SeverityFailing, probe, nil
	}
	if p.DeterministicSeverity != SeverityHealthy || probe.LossCount != 0 || probe.EndMs < p.AtUptimeMs+12000+errorMs {
		return 0, verifiedProbe{}, errors.New("predict: negative lacks quiet deterministic and future coverage")
	}
	return SeverityHealthy, probe, nil
}

func (a *ShadowAdapter) Apply(p ShadowProposal, o IndependentOutcome, now time.Time) (AdaptResult, error) {
	class, probe, err := a.verify(p, o, now)
	if err != nil {
		return AdaptResult{Reason: "rejected", Version: a.Version()}, err
	}
	if a.state.LastCommitUnixMs != 0 && (now.UnixMilli() < a.state.LastCommitUnixMs || now.UnixMilli()-a.state.LastCommitUnixMs < adaptMinCommit.Milliseconds()) {
		return AdaptResult{Reason: "wear_interval", Version: a.Version()}, nil
	}
	if !a.state.CanWrite(now, false) {
		return AdaptResult{Reason: "wear_day_budget", Version: a.Version()}, nil
	}
	logits := a.model.Forward(p.Features)
	predicted := Argmax(logits)
	if predicted == class {
		return AdaptResult{Reason: "already_correct", Version: a.Version()}, nil
	}
	candidate := a.state
	candidate.PreviousW3Delta = a.state.W3Delta
	candidate.PreviousB3Delta = a.state.B3Delta
	hidden := a.model.hidden2(p.Features)
	changed := false
	for j, h := range hidden {
		if h == 0 {
			continue
		}
		step := int16(1)
		if h >= 128 {
			step = adaptStep
		}
		for _, item := range []struct {
			index     uint8
			direction int16
		}{{class, 1}, {predicted, -1}} {
			old := candidate.W3Delta[item.index][j]
			candidate.W3Delta[item.index][j] = clampAdapt(old + item.direction*step)
			changed = changed || old != candidate.W3Delta[item.index][j]
		}
	}
	for _, item := range []struct {
		index     uint8
		direction int16
	}{{class, 1}, {predicted, -1}} {
		old := candidate.B3Delta[item.index]
		candidate.B3Delta[item.index] = clampAdapt(old + item.direction*adaptStep)
		changed = changed || old != candidate.B3Delta[item.index]
	}
	if !changed {
		return AdaptResult{Reason: "drift_cap", Version: a.Version()}, nil
	}
	proposed, err := modelWithState(a.base, candidate)
	if err != nil {
		return AdaptResult{}, err
	}
	if holdoutRegressed(&a.model, &proposed, a.holdout) {
		return AdaptResult{Reason: "holdout_rollback", Version: a.Version()}, nil
	}
	candidate.UpdateCount++
	candidate.LastOutcomeBoot = o.BootID
	candidate.LastOutcomeSequence = o.Sequence
	candidate.LastProbeSHA256 = probe.SHA256
	candidate.LastEventSHA256 = fmt.Sprintf("%x", sha256.Sum256(o.DeterministicEventJSON))
	candidate.LastActionJournalSHA256 = fmt.Sprintf("%x", sha256.Sum256(o.ActionJournalJSON))
	candidate.LastCommitUnixMs = now.UnixMilli()
	candidate.CountWrite(now)
	if err := a.store.Save(candidate); err != nil {
		return AdaptResult{Reason: "persist_failed", Version: a.Version()}, err
	}
	a.state = candidate
	a.model = proposed
	return AdaptResult{Updated: true, Reason: "shadow_update", Version: a.Version()}, nil
}

func clampAdapt(v int16) int16 {
	if v > adaptDriftCap {
		return adaptDriftCap
	}
	if v < -adaptDriftCap {
		return -adaptDriftCap
	}
	return v
}

func modelWithState(base *MLPV2, s AdaptState) (MLPV2, error) {
	m := *base
	for i := range m.W3 {
		for j := range m.W3[i] {
			v := int32(base.W3[i][j]) + int32(s.W3Delta[i][j])
			if v > 32767 || v < -32768 {
				return MLPV2{}, errors.New("predict: adapted weight overflow")
			}
			m.W3[i][j] = int16(v)
		}
	}
	for i := range m.B3 {
		v := int32(base.B3[i]) + int32(s.B3Delta[i])
		if v > 32767 || v < -32768 {
			return MLPV2{}, errors.New("predict: adapted bias overflow")
		}
		m.B3[i] = int16(v)
	}
	m.WeightsSHA256 = m.digestWeights()
	return m, nil
}

func (a *ShadowAdapter) rebuild() error {
	m, err := modelWithState(a.base, a.state)
	if err != nil {
		return err
	}
	a.model = m
	return nil
}

type classPerformance struct {
	hingeLoss   int64
	errors      int
	falseOutage int
}

func scoreHoldout(m *MLPV2, rows []FrozenExample) [OutputSize]classPerformance {
	var scores [OutputSize]classPerformance
	for _, r := range rows {
		logits := m.Forward(r.Features)
		prediction := Argmax(logits)
		score := &scores[r.Class]
		if prediction != r.Class {
			score.errors++
			if prediction == SeverityFailing {
				score.falseOutage++
			}
		}
		// The holdout has healthy and outage labels, but inference also
		// emits degradation. Either competing logit can defeat the label.
		other := max(logits[SeverityDegrading], logits[SeverityHealthy])
		if r.Class == SeverityHealthy {
			other = max(logits[SeverityDegrading], logits[SeverityFailing])
		}
		score.hingeLoss += max(0, 16+int64(other)-int64(logits[r.Class]))
	}
	return scores
}

func holdoutRegressed(current, proposed *MLPV2, rows []FrozenExample) bool {
	before, after := scoreHoldout(current, rows), scoreHoldout(proposed, rows)
	for _, class := range []uint8{SeverityHealthy, SeverityFailing} {
		if after[class].errors > before[class].errors ||
			after[class].falseOutage > before[class].falseOutage ||
			after[class].hingeLoss > before[class].hingeLoss {
			return true
		}
	}
	return false
}

// Rollback restores the previous output head, including across a restart.
// One emergency write per day is reserved beyond the 95 normal updates.
func (a *ShadowAdapter) Rollback(now time.Time) error {
	if a.state.UpdateCount == 0 || !a.state.CanWrite(now, true) {
		return errors.New("predict: rollback unavailable or wear budget exhausted")
	}
	candidate := a.state
	candidate.W3Delta = a.state.PreviousW3Delta
	candidate.B3Delta = a.state.PreviousB3Delta
	candidate.PreviousW3Delta = a.state.W3Delta
	candidate.PreviousB3Delta = a.state.B3Delta
	candidate.UpdateCount++
	candidate.LastCommitUnixMs = now.UnixMilli()
	candidate.CountWrite(now)
	m, err := modelWithState(a.base, candidate)
	if err != nil {
		return err
	}
	if err := a.store.Save(candidate); err != nil {
		return err
	}
	a.state = candidate
	a.model = m
	return nil
}
