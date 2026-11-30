package predict

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
)

// FeedbackReport compares a measured deterministic assessment and a frozen
// model with traffic over the specified interface. Overlapping windows are
// counted as observations; neither natural cause nor action-free provenance
// can be inferred from this pair of captures.
type FeedbackReport struct {
	BootID          string         `json:"kernel_boot_id"`
	Interface       string         `json:"interface"`
	Source          string         `json:"source"`
	Target          string         `json:"target"`
	Peer            string         `json:"peer"`
	ProbeSHA256     string         `json:"probe_sha256"`
	TraceSHA256     string         `json:"trace_sha256"`
	WeightsSHA256   string         `json:"weights_sha256"`
	Total           int            `json:"observations"`
	Unscored        int            `json:"unscored"`
	MissingTeacher  int            `json:"missing_teacher"`
	MissingCounters int            `json:"missing_counters"`
	Censored        int            `json:"censored"`
	Quiet           FeedbackCounts `json:"zero_loss"`
	OutagePrecursor FeedbackCounts `json:"precursor_to_observed_outage"`
}

type FeedbackCounts struct {
	Teacher [OutputSize]int `json:"teacher_healthy_degrading_failing"`
	Model   [OutputSize]int `json:"model_healthy_degrading_failing"`
}

type feedbackSample struct {
	RuleStudentVersion int               `json:"rule_student_version"`
	LearnRules         bool              `json:"learn_rules"`
	LiveStudent        *RuleStudentStats `json:"current_rule_student"`
	Boot               string            `json:"kernel_boot_id"`
	Interface          string            `json:"interface"`
	Ifindex            int               `json:"ifindex"`
	Uptime             float64           `json:"uptime_ms"`
	ErrorMS            float64           `json:"uptime_error_ms"`
	Teacher            *struct {
		Severity  *uint8 `json:"Severity"`
		Triggered *uint8 `json:"Triggered"`
	} `json:"local_rules"`
	RF struct {
		Purpose     string  `json:"model_purpose"`
		ScoreReason string  `json:"score_reason"`
		Type        string  `json:"type"`
		Version     int     `json:"trace_version"`
		Schema      string  `json:"schema_hash"`
		Weights     string  `json:"model_sha256"`
		Sequence    int     `json:"trace_sequence"`
		UnixMS      int64   `json:"unix_ms"`
		Presence    uint16  `json:"presence_mask"`
		Radio       *uint8  `json:"radio"`
		Peer        string  `json:"peer"`
		Features    []int16 `json:"features_q8_8"`
		Scored      bool    `json:"score_available"`
		Predicted   *uint8  `json:"predicted_class"`
		Logits      []int32 `json:"logits_q8_8"`
	} `json:"rf"`
}

// AuditFeedback reads an entire predict-sample stream and one t2-probe
// adaptation_v1 capture. The caller supplies expected identities explicitly.
// It cannot open a model store or mutate weights, rules or radio state.
func AuditFeedback(model *MLPV2, trace io.Reader, probeRaw []byte, peer, iface, source, target string) (FeedbackReport, error) {
	var result FeedbackReport
	mac, err := net.ParseMAC(peer)
	if model == nil || err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} ||
		iface == "" || net.ParseIP(source).To4() == nil || net.ParseIP(target).To4() == nil || source == target {
		return result, errors.New("predict: expected exact radio peer, interface and distinct IPv4 endpoints")
	}
	result.Peer, result.Interface, result.Source, result.Target = mac.String(), iface, source, target
	result.WeightsSHA256 = fmt.Sprintf("%x", model.WeightsSHA256)
	schema := fmt.Sprintf("%x", V2SchemaHash())
	h := sha256.New()
	scan := bufio.NewScanner(io.TeeReader(trace, h))
	var probe verifiedProbe
	var last feedbackSample
	for scan.Scan() {
		var sample feedbackSample
		if err := json.Unmarshal(scan.Bytes(), &sample); err != nil {
			return FeedbackReport{}, err
		}
		result.Total++
		rf := sample.RF
		if result.Total > 1800 || rf.Sequence != result.Total || sample.Interface != iface ||
			sample.Ifindex <= 0 || rf.Radio == nil || rf.Peer != result.Peer ||
			rf.Type != "predict_v2_shadow" || rf.Version != 3 || rf.Schema != schema ||
			rf.Weights != result.WeightsSHA256 || sample.Boot == "" || sample.Uptime <= 0 ||
			sample.ErrorMS <= 0 || sample.ErrorMS > 1000 || len(rf.Features) != V2InputSize {
			return FeedbackReport{}, fmt.Errorf("predict: invalid trace identity, features or timing at sample %d", result.Total)
		}
		if result.Total == 1 {
			result.BootID = sample.Boot
			probe, err = verifyProbe(probeRaw, ShadowProposal{BootID: sample.Boot, Interface: iface, Source: source, Target: target})
			if err != nil {
				return FeedbackReport{}, err
			}
			result.ProbeSHA256 = probe.SHA256
		} else if sample.Boot != result.BootID || sample.Ifindex != last.Ifindex ||
			*rf.Radio != *last.RF.Radio || sample.Uptime-last.Uptime < 1500 || sample.Uptime-last.Uptime > 2500 {
			return FeedbackReport{}, errors.New("predict: RF stream switched identity or lost cadence")
		}
		last = sample
		if !rf.Scored {
			if rf.Predicted != nil || rf.Logits != nil {
				return FeedbackReport{}, errors.New("predict: contradictory unscored row")
			}
			result.Unscored++
			continue
		}
		if result.Total < 8 {
			return FeedbackReport{}, errors.New("predict: scored RF row without a complete sampling window")
		}
		features := FeaturesV2(rf.Features)
		logits := model.Forward(features)
		class := Argmax(logits)
		if rf.Predicted == nil || *rf.Predicted != class || !slices.Equal(logits[:], rf.Logits) {
			return FeedbackReport{}, errors.New("predict: frozen integer logits differ from trace")
		}
		if sample.Teacher == nil {
			result.MissingTeacher++
			continue
		}
		if sample.Teacher.Severity == nil || sample.Teacher.Triggered == nil || *sample.Teacher.Severity > SeverityFailing {
			return FeedbackReport{}, errors.New("predict: incomplete or invalid deterministic assessment")
		}
		if err := validateAdaptFeatures(features); err != nil {
			result.MissingCounters++
			continue
		}
		bound := sample.ErrorMS + probe.AnchorErrorMs
		var counts *FeedbackCounts
		if probe.StartMs <= sample.Uptime-bound {
			switch {
			case probe.LossCount == 0 && probe.EndMs >= sample.Uptime+12000+bound:
				counts = &result.Quiet
			case probe.Outage && probe.OutageMs >= sample.Uptime+2000+bound &&
				probe.OutageMs <= sample.Uptime+10000-bound && probe.EndMs >= sample.Uptime+12000+bound:
				counts = &result.OutagePrecursor
			}
		}
		if counts == nil {
			result.Censored++
			continue
		}
		counts.Teacher[*sample.Teacher.Severity]++
		counts.Model[class]++
	}
	if err := scan.Err(); err != nil {
		return FeedbackReport{}, err
	}
	if result.Total < 8 {
		return FeedbackReport{}, errors.New("predict: incomplete RF stream")
	}
	result.TraceSHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return result, nil
}
