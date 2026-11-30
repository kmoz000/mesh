package predict

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

type RulePriorComparison struct {
	Version int              `json:"student_version"`
	Stats   RuleStudentStats `json:"same_input_preupdate_stats"`
}

type RuleStudentReplay struct {
	Alternate    *RulePriorComparison   `json:"counterfactual_student,omitempty"`
	LiveVerified int                    `json:"live_student_windows_verified,omitempty"`
	Boot         string                 `json:"boot"`
	Interface    string                 `json:"interface"`
	Peer         string                 `json:"peer"`
	RawSHA       string                 `json:"raw_trace_sha256"`
	ModelSHA     string                 `json:"weights_sha256"`
	Unlabelled   int                    `json:"scored_without_a_teacher"`
	Missing      int                    `json:"missing_rule_counters"`
	Stats        RuleStudentStats       `json:"current_rules"`
	Persistence  [OutputSize]uint64     `json:"previous_teacher_errors_by_class_cold_start_frozen"`
	Healthy      [OutputSize]uint64     `json:"always_healthy_errors_by_class"`
	Rows         []RuleStudentReplayRow `json:"rows,omitempty"`
}

type RuleStudentReplayRow struct {
	Sequence        int     `json:"sequence"`
	UnixMS          int64   `json:"unix_ms"`
	UptimeMS        float64 `json:"uptime_ms"`
	UptimeErrorMS   float64 `json:"uptime_error_ms"`
	PresenceMask    uint16  `json:"presence_mask"`
	Scored          bool    `json:"scored"`
	Teacher         *uint8  `json:"teacher,omitempty"`
	Frozen          *uint8  `json:"frozen,omitempty"`
	Student         *uint8  `json:"preupdate_student,omitempty"`
	Persistence     *uint8  `json:"previous_teacher,omitempty"`
	Baseline        uint8   `json:"always_healthy"`
	MissingCounters bool    `json:"missing_rule_counters"`
}

// ReplayRuleStudent starts cold for one recorded predict-sample session.
// Traffic outcomes never supply labels for current-rule imitation.
func ReplayRuleStudent(base *MLPV2, input io.Reader) (*RuleStudentReplay, error) {
	return replayRuleStudent(base, input, false, false)
}

// ReplayRuleStudentRows adds causal per-window scores for independently
// labelled service evaluation. Teacher imitation still updates only after
// each prediction; service outcomes are never fed to the student.
func ReplayRuleStudentRows(base *MLPV2, input io.Reader) (*RuleStudentReplay, error) {
	return replayRuleStudent(base, input, true, false)
}

// CompareRuleStudentPriors also runs the other prior on the same ordered
// teacher windows. Only the recorded version is checked against live output.
func CompareRuleStudentPriors(base *MLPV2, input io.Reader) (*RuleStudentReplay, error) {
	return replayRuleStudent(base, input, false, true)
}

// Each live epoch resets its counters with the learned weights. Keep those
// epochs separate for verification and sum them for the recording-wide report.
func (total *RuleStudentStats) addEpoch(epoch RuleStudentStats) {
	if epoch.Examples == [OutputSize]uint64{} {
		return
	}
	for i := range total.Examples {
		total.Examples[i] += epoch.Examples[i]
		total.FrozenErrors[i] += epoch.FrozenErrors[i]
		total.StudentErrors[i] += epoch.StudentErrors[i]
	}
	total.Updates += epoch.Updates
	total.LastFrozen, total.LastStudent, total.LastTeacher = epoch.LastFrozen, epoch.LastStudent, epoch.LastTeacher
}

func replayRuleStudent(base *MLPV2, input io.Reader, includeRows, compare bool) (*RuleStudentReplay, error) {
	if base == nil {
		return nil, errors.New("cannot replay without a V2 model")
	}
	var student, alternate RuleStudent
	var total, alternateTotal RuleStudentStats
	finishEpoch := func() {
		total.addEpoch(student.Stats)
		alternateTotal.addEpoch(alternate.Stats)
		student = RuleStudent{version: student.version}
		alternate = RuleStudent{version: alternate.version}
	}
	var previous feedbackSample
	var seen, unlabelled, missing, liveVerified int
	var prior uint8
	havePrior := false
	var persistenceErrors, alwaysHealthyErrors [OutputSize]uint64
	var rows []RuleStudentReplayRow
	hash := sha256.New()
	scan := bufio.NewScanner(io.TeeReader(input, hash))
	for scan.Scan() {
		var row feedbackSample
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			return nil, err
		}
		rf := row.RF
		seen++
		if seen > 1800 || rf.Sequence != seen || row.Boot == "" || row.Interface == "" || row.Ifindex <= 0 || rf.Radio == nil || rf.Peer == "" ||
			rf.Type != "predict_v2_shadow" || !row.validShadowVersion(base) || rf.Schema != fmt.Sprintf("%x", V2SchemaHash()) || rf.Weights != fmt.Sprintf("%x", base.WeightsSHA256) {
			return nil, errors.New("invalid identity, sequence or frozen model binding")
		}
		if row.RuleStudentVersion < 0 || row.RuleStudentVersion > RuleStudentVersion || (row.RuleStudentVersion != 0 && !row.LearnRules) {
			return nil, errors.New("invalid rule student version")
		}
		if seen == 1 {
			student.version = max(1, row.RuleStudentVersion)
			// Keep old version 1/2 prior comparisons reproducible.
			alternate.version = student.version - 1
			if student.version == 1 {
				alternate.version = 2
			}
		}
		if row.LiveStudent != nil && (!row.LearnRules || !rf.Scored || row.Teacher == nil) {
			return nil, errors.New("live student without a scored teacher window")
		}
		if seen > 1 && (row.RuleStudentVersion != previous.RuleStudentVersion || row.LearnRules != previous.LearnRules || row.Boot != previous.Boot || row.Ifindex != previous.Ifindex || row.Interface != previous.Interface || rf.Peer != previous.RF.Peer || *rf.Radio != *previous.RF.Radio || row.Uptime-previous.Uptime < 1500 || row.Uptime-previous.Uptime > 2500) {
			return nil, errors.New("session identity or cadence changed")
		}
		previous = row
		detail := RuleStudentReplayRow{Sequence: seen, UnixMS: rf.UnixMS, UptimeMS: row.Uptime, UptimeErrorMS: row.ErrorMS, PresenceMask: rf.Presence, Scored: rf.Scored}
		if rf.MissingAge != nil {
			missing++
			detail.MissingCounters = true
			if row.LearnRules {
				finishEpoch()
				havePrior = false
			}
			if includeRows {
				rows = append(rows, detail)
			}
			continue
		}
		if !rf.Scored {
			// Scoped service inference can explicitly abstain at any sample.
			// Preserve the row as unscored without generating a pseudo-label.
			scoped := false
			if rf.Purpose == "service_congestion_advisory" && !row.LearnRules && rf.Predicted == nil && len(rf.Logits) == 0 {
				switch rf.ScoreReason {
				case "service_profile_unavailable", "service_profile_invalid", "service_profile_mismatch", "service_profile_telemetry_unavailable", "service_profile_warmup":
					scoped = true
				}
			}
			if seen > 7 && !scoped {
				return nil, errors.New("window break inside recorded session")
			}
			if includeRows {
				rows = append(rows, detail)
			}
			continue
		}
		if seen < 8 || len(rf.Features) != V2InputSize {
			return nil, errors.New("invalid scored window")
		}
		f := FeaturesV2(rf.Features)
		logits := base.Forward(f)
		frozen := Argmax(logits)
		if !slices.Equal(rf.Logits, logits[:]) || rf.Predicted == nil || *rf.Predicted != frozen {
			return nil, errors.New("frozen score mismatches recorded integer inference")
		}
		detail.Frozen = &frozen
		studentClass := student.Predict(base, f)
		detail.Student = &studentClass
		persist := frozen
		if havePrior {
			persist = prior
		}
		detail.Persistence = &persist
		if row.Teacher == nil {
			unlabelled++
			if row.LearnRules {
				// Missing rule observations discard the live per-peer residual.
				finishEpoch()
				havePrior = false
				detail.Student, detail.Persistence = nil, nil
			}
			if includeRows {
				rows = append(rows, detail)
			}
			continue
		}
		if row.Teacher.Severity == nil || row.Teacher.Triggered == nil || *row.Teacher.Severity > SeverityFailing {
			return nil, errors.New("invalid recorded deterministic assessment")
		}
		if err := validateAdaptFeatures(f); err != nil {
			if row.LiveStudent != nil {
				return nil, errors.New("live student without eligible counters")
			}
			if row.LearnRules {
				finishEpoch()
				havePrior = false
				detail.Student, detail.Persistence = nil, nil
			}
			missing++
			detail.MissingCounters = true
			if includeRows {
				rows = append(rows, detail)
			}
			continue
		}
		label := *row.Teacher.Severity
		detail.Teacher = &label
		if persist != label {
			persistenceErrors[label]++
		}
		if label != SeverityHealthy {
			alwaysHealthyErrors[label]++
		}
		student.Observe(base, f, label)
		if compare {
			alternate.Observe(base, f, label)
		}
		if row.LearnRules {
			if row.LiveStudent == nil || *row.LiveStudent != student.Stats {
				return nil, fmt.Errorf("live student disagrees with causal replay at sample %d", seen)
			}
			liveVerified++
		}
		prior, havePrior = label, true
		if includeRows {
			rows = append(rows, detail)
		}
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if seen < 8 {
		return nil, errors.New("incomplete recording")
	}
	finishEpoch()
	var comparison *RulePriorComparison
	if compare {
		comparison = &RulePriorComparison{Version: alternate.version, Stats: alternateTotal}
	}
	return &RuleStudentReplay{
		Alternate: comparison, Boot: previous.Boot, Interface: previous.Interface, Peer: previous.RF.Peer,
		RawSHA: fmt.Sprintf("%x", hash.Sum(nil)), ModelSHA: fmt.Sprintf("%x", base.WeightsSHA256),
		LiveVerified: liveVerified, Unlabelled: unlabelled, Missing: missing,
		Stats: total, Persistence: persistenceErrors, Healthy: alwaysHealthyErrors, Rows: rows,
	}, nil
}
