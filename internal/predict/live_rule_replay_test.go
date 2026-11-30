package predict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestLiveRuleReplayRequiresExactPreupdateStats(t *testing.T) {
	bundle, err := BuiltinRuleStudentBundle()
	if err != nil {
		t.Fatal(err)
	}
	base, err := DecodeV2Shadow(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", base.WeightsSHA256); got != "5431a4f5d13947360ce5b4618f6fdd0913119cfa703486d782a7e3e97253266e" {
		t.Fatalf("unexpected factory weights: %s", got)
	}
	var features FeaturesV2
	for i := range features[:17] {
		features[i] = 128
	}
	for _, i := range []int{17, 22, 23, 24} {
		features[i] = 256
	}
	var rows [10]feedbackSample
	var student RuleStudent
	for i := range rows {
		r := &rows[i]
		r.RuleStudentVersion = RuleStudentVersion
		r.Boot, r.Interface, r.Ifindex, r.Uptime, r.LearnRules = "test-boot", "sta0", 3, float64(i+1)*2000, true
		r.RF.Type, r.RF.Version = "predict_v2_shadow", 3
		r.RF.Schema, r.RF.Weights = fmt.Sprintf("%x", V2SchemaHash()), fmt.Sprintf("%x", base.WeightsSHA256)
		r.RF.Radio, r.RF.Peer, r.RF.Sequence = new(uint8), "02:03:00:00:00:01", i+1
		if i < 7 {
			continue
		}
		r.RF.Scored, r.RF.Features = true, features[:]
		logits := base.Forward(features)
		pred := Argmax(logits)
		r.RF.Logits, r.RF.Predicted = logits[:], &pred
		if err := json.Unmarshal([]byte(`{"local_rules":{"Severity":2,"Triggered":1}}`), r); err != nil {
			t.Fatal(err)
		}
		student.Observe(base, features, 2)
		stats := student.Stats
		r.LiveStudent = &stats
	}
	replay := func() (*RuleStudentReplay, error) {
		var buf bytes.Buffer
		for _, r := range rows {
			if err := json.NewEncoder(&buf).Encode(r); err != nil {
				t.Fatal(err)
			}
		}
		return ReplayRuleStudentRows(base, &buf)
	}
	report, err := replay()
	if err != nil || report.LiveVerified != 3 {
		t.Fatalf("valid live report: %v, %v", report, err)
	}
	rows[9].LiveStudent.LastStudent ^= 1
	if _, err := replay(); err == nil {
		t.Fatal("changed pre-update prediction accepted")
	}
	rows[9].LiveStudent = nil
	if _, err := replay(); err == nil {
		t.Fatal("missing live prediction accepted")
	}
	rows[9].Teacher = nil
	report, err = replay()
	if err != nil || report.LiveVerified != 2 || report.Stats.Examples[2] != 2 || report.Unlabelled != 1 {
		t.Fatalf("last missing teacher erased preceding verified windows: %+v, %v", report, err)
	}
}
