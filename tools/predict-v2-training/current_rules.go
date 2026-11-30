package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"

	"wantasticmesh/internal/predict"
)

// Each error vector is indexed by current CheckRules severity: 0, 1, 2.
type imitationCounts struct {
	ScoredEpisodes    int    `json:"episodes_with_eligible_windows"`
	EpisodesWithClass [3]int `json:"episodes_with_teacher_class"`
	Episodes          int    `json:"episodes"`
	Raw               int    `json:"raw_observations"`
	Masked            int    `json:"missing_rule_counter"`
	Warmup            int    `json:"warming_up"`
	Scores            [3]int `json:"scored_by_teacher_class"`
	Updates           uint64 `json:"updates"`
	Student           [3]int `json:"preupdate_student_errors"`
	Frozen            [3]int `json:"frozen_errors"`
	Persistence       [3]int `json:"previous_teacher_errors"`
	Healthy           [3]int `json:"always_healthy_errors"`
}

func (c *imitationCounts) score(teacher, student, frozen, previous uint8, updates uint64) {
	c.Scores[teacher]++
	c.Updates += updates
	if student != teacher {
		c.Student[teacher]++
	}
	if frozen != teacher {
		c.Frozen[teacher]++
	}
	if previous != teacher {
		c.Persistence[teacher]++
	}
	if teacher != predict.SeverityHealthy {
		c.Healthy[teacher]++
	}
}

func evaluateCurrentRules(in io.Reader, out io.Writer) error {
	bundle, err := predict.BuiltinRuleStudentBundle()
	if err != nil {
		return err
	}
	model, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		return err
	}
	counts := map[string]*imitationCounts{}
	policies := map[string]*imitationCounts{}
	var total imitationCounts
	var counters predict.ObservationV2
	var window []predict.ObservationV2
	var learner predict.RuleStudent
	var previous uint8
	haveTeacher := false
	episode, tick := -1, -1
	var cause, policy string
	var episodeClasses [3]bool
	var groups [3]*imitationCounts
	dec := json.NewDecoder(in)
	for {
		var s reading
		if err := dec.Decode(&s); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		if s.Episode < 0 {
			return fmt.Errorf("negative episode number")
		}
		if s.Episode != episode {
			if s.Episode != episode+1 || s.Tick != 0 || s.Cause == "" || s.RetryPolicy == "" {
				return fmt.Errorf("invalid new episode at %d/%d", s.Episode, s.Tick)
			}
			episode, tick, cause, policy = s.Episode, -1, s.Cause, s.RetryPolicy
			episodeClasses = [3]bool{}
			counters = predict.ObservationV2{}
			window = nil
			learner = predict.RuleStudent{}
			haveTeacher = false
			if counts[cause] == nil {
				counts[cause] = new(imitationCounts)
			}
			if policies[policy] == nil {
				policies[policy] = new(imitationCounts)
			}
			groups = [3]*imitationCounts{&total, counts[cause], policies[policy]}
			for _, group := range groups {
				group.Episodes++
			}
		}
		if s.Tick != tick+1 || s.Cause != cause || s.RetryPolicy != policy {
			return fmt.Errorf("inconsistent observation at %d/%d", s.Episode, s.Tick)
		}
		tick = s.Tick
		for _, group := range groups {
			group.Raw++
		}
		accumulate(&counters, s)
		counters.TXRateKbps = uint16(min(counters.TXRate100Kbps, math.MaxUint16))
		counters.RXRateKbps = uint16(min(counters.RXRate100Kbps, math.MaxUint16))
		obs := counters
		// On otherwise capable firmware, lose the retry counter for three
		// readings at a fixed time unrelated to the episode's incident.
		if episode%7 == 1 && tick >= 55 && tick < 58 {
			obs.HasTXRetries = false
		}
		if !obs.HasTXFailed || !obs.HasTXRetries || !obs.HasTXPackets || !obs.HasTXRate {
			for _, group := range groups {
				group.Masked++
			}
			window = window[:0]
			learner = predict.RuleStudent{}
			haveTeacher = false
			continue
		}
		if len(window) == 8 {
			copy(window, window[1:])
			window = window[:7]
		}
		window = append(window, obs)
		if !predict.V2WindowReady(window) {
			for _, group := range groups {
				group.Warmup++
			}
			continue
		}
		features := predict.ExtractV2(window)
		var maxRate uint16
		for _, v := range window {
			maxRate = max(maxRate, v.TXRateKbps)
		}
		frozen := predict.Argmax(model.Forward(features))
		student := learner.Predict(model, features)
		// On cold start the existing replay uses the frozen class.
		persist := previous
		if !haveTeacher {
			persist = frozen
		}
		teacher := predict.CheckRules(obs.Observation, window[6].Observation, maxRate).Severity
		updates := learner.Stats.Updates
		learner.Observe(model, features, teacher)
		if learner.Stats.LastStudent != student || learner.Stats.LastFrozen != frozen {
			return fmt.Errorf("pre-update score mismatch")
		}
		change := learner.Stats.Updates - updates
		for _, group := range groups {
			if episodeClasses == [3]bool{} {
				group.ScoredEpisodes++
			}
			if !episodeClasses[teacher] {
				group.EpisodesWithClass[teacher]++
			}
			group.score(teacher, student, frozen, persist, change)
		}
		episodeClasses[teacher] = true
		previous, haveTeacher = teacher, true
	}
	if total.Raw == 0 {
		return fmt.Errorf("empty observation stream")
	}
	return json.NewEncoder(out).Encode(struct {
		Version       int                         `json:"student_version"`
		Total         imitationCounts             `json:"total"`
		ByScenario    map[string]*imitationCounts `json:"by_scenario"`
		ByRetryPolicy map[string]*imitationCounts `json:"by_retry_regime"`
	}{predict.RuleStudentVersion, total, counts, policies})
}
