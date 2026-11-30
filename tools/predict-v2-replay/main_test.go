package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func syntheticRow(seq, uptime uint64, boot string, packets uint32) string {
	x := map[string]any{
		"kind": "status", "sequence": seq, "captured_uptime_ms": uptime,
		"node_id": "node-a", "agent_boot": boot, "link_count": 1,
		"status": map[string]any{
			"role": "agent", "node_id": "node-a", "boot": boot,
			"links": []any{map[string]any{"peer_mac": "aabbccddeeff", "radio": 2}},
			"link_telemetry": []any{map[string]any{
				"peer_mac": "aabbccddeeff", "radio": 2, "signal_dbm": -45,
				"tx_mbps": 4800.0, "rx_mbps": 6400.0,
				"tx_bytes": 50000 + packets, "rx_bytes": 100000 + packets,
				"tx_bytes_bits": 32, "rx_bytes_bits": 32,
				"tx_packets": packets, "tx_retries": packets / 10, "tx_failed": 0,
				"tx_duration_available": false, "rx_duration_available": false,
			}}, "surveys": []any{},
		},
	}
	b, _ := json.Marshal(x)
	return string(b)
}
func synthetic(rows ...string) string {
	return `{"kind":"header","schema":1,"kernel_boot_id":"kernel-a"}` + "\n" + strings.Join(rows, "\n") + "\n"
}
func TestReplayMissingAndUint32Rates(t *testing.T) {
	var dst bytes.Buffer
	r, err := replay(strings.NewReader(synthetic(syntheticRow(1, 1000, "agent-a", 100), syntheticRow(2, 3000, "agent-a", 200))), &dst, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.FeatureRows != 2 || r.MaxRate100Kbps != [2]uint32{48000, 64000} || r.MissingTXDuration != 2 || r.MissingSurvey != 2 || r.CounterResets != 0 {
		t.Fatalf("bad report: %+v", r)
	}
	var f []featureRow
	for _, line := range strings.Split(strings.TrimSpace(dst.String()), "\n") {
		var row featureRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		f = append(f, row)
	}
	if f[1].Features[17] != 256 || f[1].Features[18] != 256 || f[1].Features[19] != 0 || f[1].Features[20] != 0 || f[1].Features[21] != 0 {
		t.Fatalf("presence mask wrong: %v", f[1].Features)
	}
	if f[0].Features[22] != 0 || f[1].Features[22] != 256 || f[1].Features[23] != 256 || f[1].Features[24] != 0 || f[1].Features[25] != 256 || f[1].Features[26] != 256 || f[1].Features[5] != 128 {
		t.Fatalf("counter availability or fail ratio wrong: first=%v second=%v", f[0].Features, f[1].Features)
	}
	if f[1].Features[7] <= 100 || f[1].Features[9] <= f[1].Features[7] {
		t.Fatalf("rates collapsed or reversed: %v", f[1].Features)
	}
}
func TestReplayCounterResetStartsWindow(t *testing.T) {
	var dst bytes.Buffer
	r, err := replay(strings.NewReader(synthetic(syntheticRow(1, 1000, "agent-a", 100), syntheticRow(2, 3000, "agent-a", 200), syntheticRow(3, 5000, "agent-a", 20))), &dst, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.CounterResets != 1 {
		t.Fatalf("counter resets=%d", r.CounterResets)
	}
	var last featureRow
	lines := strings.Split(strings.TrimSpace(dst.String()), "\n")
	if err := json.Unmarshal([]byte(lines[2]), &last); err != nil {
		t.Fatal(err)
	}
	if last.Generation != 1 || last.Features[4] != 128 || last.Features[11] != 128 {
		t.Fatalf("stale counter deltas: %+v", last)
	}
}
func TestReplayRejectsSequenceAndBootChanges(t *testing.T) {
	for _, rows := range [][]string{
		{syntheticRow(1, 1000, "agent-a", 100), syntheticRow(3, 3000, "agent-a", 200)},
		{syntheticRow(1, 1000, "agent-a", 100), syntheticRow(2, 3000, "agent-b", 200)},
		{syntheticRow(1, 1000, "agent-a", 100), syntheticRow(2, 900, "agent-a", 200)},
	} {
		if _, err := replay(strings.NewReader(synthetic(rows...)), &bytes.Buffer{}, nil); err == nil {
			t.Fatalf("accepted invalid capture: %v", rows)
		}
	}
}
func TestRateRejectsUnsupportedPrecision(t *testing.T) {
	v := 1.23
	if _, err := rate100Kbps(&v); err == nil {
		t.Fatal("accepted precision absent from 100kbps wire unit")
	}
}
