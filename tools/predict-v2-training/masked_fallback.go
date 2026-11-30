package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"

	"wantasticmesh/internal/predict"
)

// An episode number determines the schedule. It never depends on signal,
// traffic, model output or teacher labels. Return one-based age in the gap.
func gapAge(episode, tick int) int {
	first, second := 3, 12
	if episode%2 == 1 {
		first, second = second, first
	}
	for _, interval := range [][2]int{{24 + episode*7%12, first}, {72 + episode*11%12, second}} {
		age := tick - interval[0] + 1
		if age >= 1 && age <= interval[1] {
			return age
		}
	}
	return 0
}

func pushObservation(window []predict.ObservationV2, obs predict.ObservationV2) []predict.ObservationV2 {
	if len(window) == 8 {
		copy(window, window[1:])
		window = window[:7]
	}
	return append(window, obs)
}

func currentSeverity(window []predict.ObservationV2) uint8 {
	var fastest uint32
	for _, obs := range window {
		if obs.HasTXRate {
			fastest = max(fastest, obs.TXRate100Kbps)
		}
	}
	cur := window[7]
	return predict.CheckRulesWithTXRate(cur.Observation, window[6].Observation, cur.TXRate100Kbps, cur.HasTXRate, fastest).Severity
}

type gapScore struct {
	Rows                    int `json:"rows"`
	ColdAbstentions         int `json:"cold_policy_abstentions"`
	TeacherChanges          int `json:"oracle_differs_from_last_known"`
	RetainedCorrectOnChange int `json:"retained_correct_when_teacher_changed"`
	RetainedWrongOnStable   int `json:"retained_wrong_when_teacher_unchanged"`
	FloorRaised             int `json:"visible_floor_raised_student"`
	// Rows are ordered by true severity; columns by model prediction.
	Frozen      [3][3]int `json:"frozen"`
	LastTeacher [3][3]int `json:"last_known_teacher"`
	Retained    [3][3]int `json:"retained_student"`
	Constrained [3][3]int `json:"visible_floor_constrained_student"`
}

func (s *gapScore) record(oracle, frozen, previous, retained, constrained uint8) {
	s.Rows++
	if constrained > retained {
		s.FloorRaised++
	}
	s.ColdAbstentions++
	if oracle != previous {
		s.TeacherChanges++
		if retained == oracle {
			s.RetainedCorrectOnChange++
		}
	} else if retained != oracle {
		s.RetainedWrongOnStable++
	}
	s.Frozen[oracle][frozen]++
	s.LastTeacher[oracle][previous]++
	s.Retained[oracle][retained]++
	s.Constrained[oracle][constrained]++
}

type maskedResult struct {
	Episodes               int                  `json:"episodes"`
	Raw                    int                  `json:"raw_observations"`
	Masked                 int                  `json:"masked_rows"`
	Gaps                   int                  `json:"gaps"`
	VisibleTeacherExamples int                  `json:"visible_teacher_examples"`
	WarmingUp              int                  `json:"unmasked_warmup_rows"`
	Version                int                  `json:"student_version"`
	ByAge                  map[string]*gapScore `json:"by_gap_age"`
	ByScenario             map[string]*gapScore `json:"by_scenario"`
}

func evaluateMaskedFallback(in io.Reader, out io.Writer, cold predict.RuleStudent) error {
	bundle, err := predict.BuiltinRuleStudentBundle()
	if err != nil {
		return err
	}
	model, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		return err
	}
	result := maskedResult{Version: cold.Version(), ByAge: make(map[string]*gapScore), ByScenario: make(map[string]*gapScore)}
	dec := json.NewDecoder(in)
	var raw predict.ObservationV2
	var truth, input []predict.ObservationV2
	var student predict.RuleStudent
	var prior uint8
	var havePrior bool
	episode, tick, streak := -1, -1, 0
	var cause string
	for {
		var s reading
		if err := dec.Decode(&s); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		if s.Episode < 0 {
			return errors.New("negative episode")
		}
		if s.Episode != episode {
			if s.Episode != episode+1 || s.Tick != 0 || s.Cause == "" {
				return errors.New("invalid new episode")
			}
			episode, tick, cause = s.Episode, -1, s.Cause
			streak = 0
			havePrior = false
			raw = predict.ObservationV2{}
			truth = nil
			input = nil
			student = cold
			result.Episodes++
			if result.ByScenario[cause] == nil {
				result.ByScenario[cause] = new(gapScore)
			}
		}
		if s.Tick != tick+1 || s.Cause != cause {
			return fmt.Errorf("observation discontinuity at %d/%d", s.Episode, s.Tick)
		}
		tick = s.Tick
		result.Raw++
		accumulate(&raw, s)
		// All episodes are counter-capable in this paired availability assay.
		raw.HasTXFailed = true
		raw.TXRateKbps = uint16(min(raw.TXRate100Kbps, math.MaxUint16))
		raw.RXRateKbps = uint16(min(raw.RXRate100Kbps, math.MaxUint16))
		truth = pushObservation(truth, raw)
		visible := raw
		age := gapAge(episode, tick)
		if age != 0 {
			visible.HasTXFailed = false
			visible.TXFailed = 0 // erase the value as well as its presence bit
		}
		input = pushObservation(input, visible)
		if age == 0 {
			streak++
			if streak < 8 || !predict.V2WindowReady(input) {
				result.WarmingUp++
				continue
			}
			// Only labels computed from a fully visible history can change the head.
			prior = currentSeverity(input)
			havePrior = true
			student.Observe(model, predict.ExtractV2(input), prior)
			result.VisibleTeacherExamples++
			continue
		}
		streak = 0
		result.Masked++
		if age == 1 {
			result.Gaps++
		}
		if !havePrior || !predict.V2WindowReady(truth) || !predict.V2WindowReady(input) {
			return errors.New("invalid gap without warmed history")
		}
		f := predict.ExtractV2(input)
		if f[24] != 0 || f[5] != 128 {
			return errors.New("missing failure feature did not take its neutral encoding")
		}
		frozen := predict.Argmax(model.Forward(f))
		prediction := student.Predict(model, f)
		floor := predict.VisibleSeverityFloor(input, true) // generated RSSI is present at every tick
		constrained := max(prediction, floor.Severity)
		oracle := currentSeverity(truth) // evaluation only, after both predictions
		ageGroup := "4-12"
		if age <= 3 {
			ageGroup = fmt.Sprint(age)
		}
		if result.ByAge[ageGroup] == nil {
			result.ByAge[ageGroup] = new(gapScore)
		}
		result.ByAge[ageGroup].record(oracle, frozen, prior, prediction, constrained)
		result.ByScenario[cause].record(oracle, frozen, prior, prediction, constrained)
	}
	if result.Masked == 0 {
		return errors.New("no eligible masked observations")
	}
	return json.NewEncoder(out).Encode(result)
}
