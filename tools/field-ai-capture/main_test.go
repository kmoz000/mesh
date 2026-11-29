package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func statusAt(at time.Time, complete bool) []byte {
	return []byte(fmt.Sprintf(`{"schema":1,"role":"agent","node_id":"%s","boot":"%s","at":%q,"link_telemetry":[{"model_sample_complete":%t}]}`,
		strings.Repeat("ab", 16), strings.Repeat("cd", 16), at.UTC().Format(time.RFC3339), complete))
}

func TestCaptureStatusPreservesValidityAndMissingFeatures(t *testing.T) {
	now := time.Date(2026, 11, 29, 1, 2, 3, 0, time.UTC)
	row := captureStatus(statusAt(now, false), now.Add(2*time.Second), 1000, 0, 1, 5*time.Second)
	if row.Error != "" || row.LinkCount != 1 || row.CompleteLinkCount != 0 || len(row.Status) == 0 || len(row.StatusSHA256) != 64 {
		t.Fatalf("missing features misrepresented: %+v", row)
	}
	complete := captureStatus(statusAt(now, true), now.Add(time.Second), 2000, 0, 2, 5*time.Second)
	if complete.CompleteLinkCount != 1 {
		t.Fatalf("complete feature flag lost: %+v", complete)
	}
}

func TestCaptureStatusRejectsStaleWrongRoleAndOversize(t *testing.T) {
	now := time.Date(2026, 11, 29, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct {
		name string
		raw  []byte
		at   time.Time
		want string
	}{
		{"stale", statusAt(now, false), now.Add(6 * time.Second), "stale_or_future_status"},
		{"wrong role", []byte(`{"schema":1,"role":"controller"}`), now, "invalid_agent_status"},
		{"oversize", make([]byte, maxStatusBytes+1), now, "missing_or_oversize_status"},
	} {
		row := captureStatus(tc.raw, tc.at, 0, 0, 1, 5*time.Second)
		if row.Error != tc.want || row.Status != nil {
			t.Fatalf("%s: row=%+v", tc.name, row)
		}
	}
}
