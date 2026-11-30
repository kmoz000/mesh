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

type RuleStudentReplay struct {
	Boot        string             `json:"boot"`
	Interface   string             `json:"interface"`
	Peer        string             `json:"peer"`
	RawSHA      string             `json:"raw_trace_sha256"`
	ModelSHA    string             `json:"weights_sha256"`
	Unlabelled  int                `json:"scored_without_a_teacher"`
	Missing     int                `json:"missing_rule_counters"`
	Stats       RuleStudentStats   `json:"current_rules"`
	Persistence [OutputSize]uint64 `json:"previous_teacher_errors_by_class_cold_start_frozen"`
	Healthy     [OutputSize]uint64 `json:"always_healthy_errors_by_class"`
}

// ReplayRuleStudent starts cold for one recorded predict-sample session.
// Traffic outcomes never supply labels for current-rule imitation.
func ReplayRuleStudent(base *MLPV2, input io.Reader) (*RuleStudentReplay, error) {
	if base == nil {
		return nil, errors.New("cannot replay without a V2 model")
	}
	var student RuleStudent
	var previous feedbackSample
	var seen, unlabelled, missing int
	var prior uint8
	havePrior := false
	var persistenceErrors, alwaysHealthyErrors [OutputSize]uint64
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
			rf.Type != "predict_v2_shadow" || rf.Version != 3 || rf.Schema != fmt.Sprintf("%x", V2SchemaHash()) || rf.Weights != fmt.Sprintf("%x", base.WeightsSHA256) {
			return nil, errors.New("invalid identity, sequence or frozen model binding")
		}
		if seen > 1 && (row.Boot != previous.Boot || row.Ifindex != previous.Ifindex || row.Interface != previous.Interface || rf.Peer != previous.RF.Peer || *rf.Radio != *previous.RF.Radio || row.Uptime-previous.Uptime < 1500 || row.Uptime-previous.Uptime > 2500) {
			return nil, errors.New("session identity or cadence changed")
		}
		previous = row
		if !rf.Scored {
			if seen > 7 {
				return nil, errors.New("window break inside recorded session")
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
		if row.Teacher == nil {
			unlabelled++
			continue
		}
		if row.Teacher.Severity == nil || row.Teacher.Triggered == nil || *row.Teacher.Severity > SeverityFailing {
			return nil, errors.New("invalid recorded deterministic assessment")
		}
		if err := validateAdaptFeatures(f); err != nil {
			missing++
			continue
		}
		label := *row.Teacher.Severity
		persist := frozen
		if havePrior {
			persist = prior
		}
		if persist != label {
			persistenceErrors[label]++
		}
		if label != SeverityHealthy {
			alwaysHealthyErrors[label]++
		}
		student.Observe(base, f, label)
		prior, havePrior = label, true
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if seen < 8 {
		return nil, errors.New("incomplete recording")
	}
	return &RuleStudentReplay{previous.Boot, previous.Interface, previous.RF.Peer, fmt.Sprintf("%x", hash.Sum(nil)), fmt.Sprintf("%x", base.WeightsSHA256), unlabelled, missing, student.Stats, persistenceErrors, alwaysHealthyErrors}, nil
}
