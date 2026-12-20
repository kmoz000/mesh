//go:build linux

package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBoundedCaptureWritesPrivateStatusHistory(t *testing.T) {
	dir := t.TempDir()
	statusPath, outputPath := filepath.Join(dir, "status.json"), filepath.Join(dir, "capture.jsonl")
	if err := os.WriteFile(statusPath, statusAt(time.Now(), false), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(statusPath, outputPath, "agent", 500*time.Millisecond, time.Second, 5*time.Second, 1<<20); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(outputPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("capture permissions: %v, %v", info, err)
	}
	file, err := os.Open(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scan := bufio.NewScanner(file)
	var rows []map[string]any
	for scan.Scan() {
		var row map[string]any
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0]["kind"] != "header" || rows[1]["kind"] != "status" || rows[2]["kind"] != "status" ||
		rows[1]["status"] == nil || rows[2]["status"] == nil ||
		rows[1]["captured_uptime_error_ms"].(float64) < 10 || rows[2]["captured_uptime_error_ms"].(float64) < 10 {
		t.Fatalf("capture rows=%+v", rows)
	}
}
