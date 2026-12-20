package predict

import (
	"bufio"
	"bytes"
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
	BootID           string         `json:"kernel_boot_id"`
	Interface        string         `json:"interface"`
	Source           string         `json:"source"`
	Target           string         `json:"target"`
	Peer             string         `json:"peer"`
	ProbeSHA256      string         `json:"probe_sha256"`
	TraceSHA256      string         `json:"trace_sha256"`
	WeightsSHA256    string         `json:"weights_sha256"`
	Total            int            `json:"observations"`
	MissingTelemetry int            `json:"missing_telemetry,omitempty"`
	Unscored         int            `json:"unscored"`
	MissingTeacher   int            `json:"missing_teacher"`
	MissingCounters  int            `json:"missing_counters"`
	Censored         int            `json:"censored"`
	Quiet            FeedbackCounts `json:"zero_loss"`
	OutagePrecursor  FeedbackCounts `json:"precursor_to_observed_outage"`
}

type FeedbackCounts struct {
	Teacher [OutputSize]int `json:"teacher_healthy_degrading_failing"`
	Model   [OutputSize]int `json:"model_healthy_degrading_failing"`
}

type feedbackSample struct {
	Kind               string            `json:"kind"`
	Index              int               `json:"sample_index"`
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
		MissingAge  *struct {
			AtZero         []int16 `json:"features_at_zero_age_q8_8"`
			Lower          []int32 `json:"lower_logits_q8_8"`
			Upper          []int32 `json:"upper_logits_q8_8"`
			CertifiedClass *uint8  `json:"certified_class"`
		} `json:"missing_inactivity"`
		Scored    bool    `json:"score_available"`
		Predicted *uint8  `json:"predicted_class"`
		Logits    []int32 `json:"logits_q8_8"`
	} `json:"rf"`
}

// A bounded missing-age row carries no point feature, frozen prediction or
// teacher label. Keep it in sequence without supplying it to point training.
func (s *feedbackSample) validShadowVersion(model *MLPV2) bool {
	rf := s.RF
	if rf.Version == 3 {
		return rf.MissingAge == nil
	}
	a := rf.MissingAge
	if rf.Version != 4 || a == nil || len(a.AtZero) != V2InputSize || a.AtZero[10] != 0 ||
		rf.Features != nil || rf.Scored || rf.Logits != nil || rf.Predicted != nil || s.Teacher != nil || s.LiveStudent != nil {
		return false
	}
	if rf.ScoreReason != "station_inactivity_unreported" {
		return a.Lower == nil && a.Upper == nil && a.CertifiedClass == nil
	}
	want := BoundInactivity(FeaturesV2(a.AtZero), model)
	if !slices.Equal(a.Lower, want.Lower[:]) || !slices.Equal(a.Upper, want.Upper[:]) {
		return false
	}
	if want.CertifiedClass == nil {
		return a.CertifiedClass == nil
	}
	return a.CertifiedClass != nil && *a.CertifiedClass == *want.CertifiedClass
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
	var previousUptime float64
	var ifindex, segmentRows int
	var radio *uint8
	var indexed bool
	for scan.Scan() {
		var sample feedbackSample
		if err := json.Unmarshal(scan.Bytes(), &sample); err != nil {
			return FeedbackReport{}, err
		}
		result.Total++
		if result.Total == 1 {
			indexed = sample.Index != 0
			result.BootID = sample.Boot
			probe, err = verifyProbe(probeRaw, ShadowProposal{BootID: sample.Boot, Interface: iface, Source: source, Target: target})
			if err != nil {
				return FeedbackReport{}, err
			}
			result.ProbeSHA256 = probe.SHA256
		}
		if result.Total > 1800 || sample.Interface != iface || sample.Boot == "" || sample.Boot != result.BootID ||
			sample.Uptime <= 0 || sample.ErrorMS <= 0 || sample.ErrorMS > 1000 ||
			(indexed && sample.Index != result.Total) || (!indexed && sample.Index != 0) ||
			(result.Total > 1 && (sample.Uptime-previousUptime < 1500 || sample.Uptime-previousUptime > 2500)) ||
			sample.Ifindex < 0 || (ifindex > 0 && sample.Ifindex != ifindex) {
			return FeedbackReport{}, fmt.Errorf("predict: invalid stream identity, index or cadence at sample %d", result.Total)
		}
		previousUptime = sample.Uptime
		if sample.Ifindex > 0 {
			ifindex = sample.Ifindex
		}
		if sample.Kind == "missing_peer" {
			if !indexed || !validFeedbackGap(scan.Bytes(), result.Peer) {
				return FeedbackReport{}, fmt.Errorf("predict: invalid telemetry gap at sample %d", result.Total)
			}
			result.MissingTelemetry++
			segmentRows = 0
			continue
		}
		segmentRows++
		rf := sample.RF
		if sample.Kind != "" || sample.Ifindex <= 0 || rf.Sequence != segmentRows || rf.Radio == nil ||
			(radio != nil && *rf.Radio != *radio) || rf.Peer != result.Peer ||
			rf.Type != "predict_v2_shadow" || !sample.validShadowVersion(model) || rf.Schema != schema ||
			rf.Weights != result.WeightsSHA256 || (rf.Version == 3 && len(rf.Features) != V2InputSize) {
			return FeedbackReport{}, fmt.Errorf("predict: invalid RF identity, features or sequence at sample %d", result.Total)
		}
		radio = rf.Radio
		if !rf.Scored {
			if rf.Predicted != nil || rf.Logits != nil {
				return FeedbackReport{}, errors.New("predict: contradictory unscored row")
			}
			result.Unscored++
			continue
		}
		if segmentRows < 8 {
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
	if result.Total < 8 || radio == nil {
		return FeedbackReport{}, errors.New("predict: incomplete RF stream")
	}
	result.TraceSHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return result, nil
}

// SampleGap records one acquisition interval without a usable RF observation.
type SampleGap struct {
	Peer      string  `json:"peer,omitempty"`
	Kind      string  `json:"kind"`
	Boot      string  `json:"kernel_boot_id"`
	Interface string  `json:"interface"`
	Ifindex   int     `json:"ifindex"`
	Index     int     `json:"sample_index"`
	Uptime    float64 `json:"uptime_ms"`
	ErrorMS   float64 `json:"uptime_error_ms"`
	Reason    string  `json:"reason"`
}

// Reject any payload or teacher alongside a gap, including empty score objects.
func validFeedbackGap(raw []byte, peer string) bool {
	var gap SampleGap
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&gap) != nil || (gap.Peer != "" && gap.Peer != peer) {
		return false
	}
	switch gap.Reason {
	case "interface_read_error", "interface_unavailable", "interface_mode_unavailable", "station_read_error", "peer_rssi_unavailable":
		return true
	}
	return false
}
