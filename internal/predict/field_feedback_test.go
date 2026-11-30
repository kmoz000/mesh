package predict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFeedbackReplayBindsTheFrozenModelAndIndependentTraffic(t *testing.T) {
	a, _, f := adaptFixture(t, 2, 2)
	network := a.Model()
	probe, _ := probeFixture(t, time.Unix(100000, 0), false)
	var doc map[string]any
	if err := json.Unmarshal(probe, &doc); err != nil {
		t.Fatal(err)
	}
	for _, sample := range doc["samples"].([]any) {
		row := sample.(map[string]any)
		row["sent_uptime_ms"] = row["sent_uptime_ms"].(float64) + 10000
		row["reply_uptime_ms"] = row["reply_uptime_ms"].(float64) + 10000
	}
	doc["run_sequence"] = 11000
	probe, _ = json.Marshal(doc)
	var trace bytes.Buffer
	for i := 0; i < 9; i++ {
		rf := map[string]any{"type": "predict_v2_shadow", "trace_version": 3,
			"schema_hash": fmt.Sprintf("%x", V2SchemaHash()), "trace_sequence": i + 1,
			"model_sha256": fmt.Sprintf("%x", network.WeightsSHA256), "radio": 3,
			"peer": "02:03:7f:12:dd:df", "features_q8_8": f}
		sample := map[string]any{"ifindex": 121, "interface": "wmbhsta0", "kernel_boot_id": "kernel-boot-123",
			"uptime_ms": 1000 + 2000*i, "uptime_error_ms": 10, "rf": rf}
		if i >= 7 {
			scores := network.Forward(f)
			rf["score_available"], rf["logits_q8_8"], rf["predicted_class"] = true, scores, Argmax(scores)
			sample["local_rules"] = RuleResult{}
		}
		if err := json.NewEncoder(&trace).Encode(sample); err != nil {
			t.Fatal(err)
		}
	}
	validate := func(text, name string, raw []byte) (FeedbackReport, error) {
		return AuditFeedback(network, strings.NewReader(text), raw, "02:03:7f:12:dd:df", name, "10.98.98.2", "10.98.98.1")
	}
	report, err := validate(trace.String(), "wmbhsta0", probe)
	if err != nil || report.Quiet.Teacher != [3]int{2, 0, 0} || report.Quiet.Model != [3]int{2, 0, 0} ||
		report.Total != 9 || report.Unscored != 7 || report.Censored != 0 {
		t.Fatalf("wrong feedback counts: %+v %v", report, err)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"changed boot", "kernel-boot-123", "other-boot"},
		{"missing row", `"trace_sequence":8`, `"trace_sequence":9`},
		{"foreign peer", "02:03:7f:12:dd:df", "02:03:7f:12:dd:ee"},
		{"changed prediction", `"predicted_class":0`, `"predicted_class":2`},
		{"incomplete teacher", `"Severity":0`, `"Other":0`},
	} {
		if _, err := validate(strings.Replace(trace.String(), tc.old, tc.new, 1), "wmbhsta0", probe); err == nil {
			t.Errorf("%s accepted", tc.name)
		}
	}
	// A gap ends the current feature window. Only rows following a complete
	// independent re-warm may contribute new estimates.
	makeGapTrace := func(mutator func([]map[string]any)) string {
		t.Helper()
		var rows []map[string]any
		appendRow := func(row map[string]any) {
			row["sample_index"] = len(rows) + 1
			row["uptime_ms"] = 1000 + 2000*len(rows)
			rows = append(rows, row)
		}
		gap := func(index int) map[string]any {
			return map[string]any{"kind": "missing_peer", "reason": "peer_rssi_unavailable",
				"ifindex": index, "interface": "wmbhsta0", "kernel_boot_id": "kernel-boot-123", "uptime_error_ms": 10}
		}
		appendRow(gap(0))
		for segment := 0; segment < 2; segment++ {
			for _, line := range strings.Split(strings.TrimSpace(trace.String()), "\n") {
				var row map[string]any
				if err := json.Unmarshal([]byte(line), &row); err != nil {
					t.Fatal(err)
				}
				appendRow(row)
			}
			if segment == 0 {
				appendRow(gap(121))
				appendRow(gap(121))
			}
		}
		if mutator != nil {
			mutator(rows)
		}
		var buf bytes.Buffer
		for _, row := range rows {
			if err := json.NewEncoder(&buf).Encode(row); err != nil {
				t.Fatal(err)
			}
		}
		return buf.String()
	}
	mixed, err := validate(makeGapTrace(nil), "wmbhsta0", probe)
	if err != nil || mixed.Total != 21 || mixed.Unscored != 14 || mixed.MissingTelemetry != 3 ||
		mixed.Quiet.Model[0]+mixed.Censored != 4 {
		t.Fatalf("incorrect gap and segment accounting: %+v %v", mixed, err)
	}
	for name, edit := range map[string]func([]map[string]any){
		"gap falsely scored":  func(r []map[string]any) { r[10]["rf"] = map[string]any{} },
		"gap with teacher":    func(r []map[string]any) { r[10]["local_rules"] = map[string]any{} },
		"wrong peer in gap":   func(r []map[string]any) { r[10]["peer"] = "02:00:00:00:00:09" },
		"unknown gap reason":  func(r []map[string]any) { r[10]["reason"] = "unknown" },
		"replacement ifindex": func(r []map[string]any) { r[12]["ifindex"] = 122 },
		"early score": func(r []map[string]any) {
			rf := r[20]["rf"].(map[string]any)
			r[12]["rf"] = rf
			rf["trace_sequence"] = 1
		},
		"sequence across gap":    func(r []map[string]any) { r[12]["rf"].(map[string]any)["trace_sequence"] = 10 },
		"missing scheduled slot": func(r []map[string]any) { r[10]["sample_index"] = 12 },
		"wrong peer after gap":   func(r []map[string]any) { r[12]["rf"].(map[string]any)["peer"] = "02:00:00:00:00:07" },
	} {
		if _, err := validate(makeGapTrace(edit), "wmbhsta0", probe); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	doc["interface"] = "br-lan"
	bridge, _ := json.Marshal(doc)
	if _, err := validate(trace.String(), "wmbhsta0", bridge); err == nil {
		t.Fatal("bridge probe counted as radio-bound traffic")
	}
}
