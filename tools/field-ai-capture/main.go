// field-ai-capture records bounded, read-only agent status histories for later
// device/time holdout and independent traffic labeling. It never enables AI.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxStatusBytes = 256 << 10

type statusHeader struct {
	Schema        int               `json:"schema"`
	Role          string            `json:"role"`
	NodeID        string            `json:"node_id"`
	Boot          string            `json:"boot"`
	At            string            `json:"at"`
	LinkTelemetry []json.RawMessage `json:"link_telemetry"`
}

type captureRow struct {
	Kind              string          `json:"kind"`
	Sequence          int             `json:"sequence"`
	CapturedAt        string          `json:"captured_at"`
	CapturedUptimeMS  float64         `json:"captured_uptime_ms"`
	UptimeErrorMS     float64         `json:"captured_uptime_error_ms,omitempty"`
	SchedulerLateMS   float64         `json:"scheduler_late_ms"`
	StatusAgeMS       float64         `json:"status_age_ms,omitempty"`
	StatusSHA256      string          `json:"status_sha256,omitempty"`
	NodeID            string          `json:"node_id,omitempty"`
	StatusRole        string          `json:"status_role,omitempty"`
	AgentBoot         string          `json:"agent_boot,omitempty"`
	LinkCount         int             `json:"link_count,omitempty"`
	CompleteLinkCount int             `json:"complete_link_count,omitempty"`
	Error             string          `json:"error,omitempty"`
	Status            json.RawMessage `json:"status,omitempty"`
}

func uptimeMS() (float64, error) {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	parts := strings.Fields(string(raw))
	if len(parts) == 0 {
		return 0, errors.New("empty uptime")
	}
	seconds, err := strconv.ParseFloat(parts[0], 64)
	if err != nil || seconds < 0 {
		return 0, errors.New("invalid uptime")
	}
	return seconds * 1000, nil
}

func validHexID(s string, bytes int) bool {
	decoded, err := hex.DecodeString(s)
	return err == nil && len(decoded) == bytes
}

// captureStatus accepts only the documented local agent status contract. A
// missing or stale snapshot yields a data gap, never a fabricated RF sample.
func captureStatus(raw []byte, now time.Time, uptime, late float64, seq int, maxAge time.Duration, expectedRole string) captureRow {
	row := captureRow{Kind: "status", Sequence: seq, CapturedAt: now.UTC().Format(time.RFC3339Nano),
		CapturedUptimeMS: uptime, SchedulerLateMS: late}
	if len(raw) == 0 || len(raw) > maxStatusBytes {
		row.Error = "missing_or_oversize_status"
		return row
	}
	var status statusHeader
	if err := json.Unmarshal(raw, &status); err != nil || status.Schema != 1 || status.Role != expectedRole ||
		!validHexID(status.NodeID, 16) || (expectedRole == "agent" && !validHexID(status.Boot, 8)) {
		row.Error = "invalid_status_role_or_identity"
		return row
	}
	at, err := time.Parse(time.RFC3339, status.At)
	if err != nil || at.After(now.Add(time.Second)) || now.Sub(at) > maxAge {
		row.Error = "stale_or_future_status"
		return row
	}
	row.StatusAgeMS = float64(now.Sub(at)) / float64(time.Millisecond)
	row.NodeID, row.StatusRole = status.NodeID, status.Role
	if expectedRole == "agent" {
		row.AgentBoot, row.LinkCount = status.Boot, len(status.LinkTelemetry)
	}
	for _, rawLink := range status.LinkTelemetry {
		var link struct {
			ModelSampleComplete bool `json:"model_sample_complete"`
		}
		if json.Unmarshal(rawLink, &link) != nil {
			row.Error = "invalid_link_telemetry"
			return row
		}
		if link.ModelSampleComplete {
			row.CompleteLinkCount++
		}
	}
	hash := sha256.Sum256(raw)
	row.StatusSHA256 = hex.EncodeToString(hash[:])
	row.Status = append(json.RawMessage(nil), raw...)
	return row
}

func run(statusPath, outputPath, role string, interval, duration, maxAge time.Duration, maxBytes int64) error {
	if interval < 500*time.Millisecond || duration < interval || duration > 24*time.Hour ||
		(role != "agent" && role != "controller") ||
		maxAge <= 0 || maxBytes < 1<<20 || maxBytes > 1<<30 || duration/interval > 100000 {
		return errors.New("invalid capture bounds")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	writer := bufio.NewWriterSize(file, 64<<10)
	enc := json.NewEncoder(writer)
	source := "wmeshd-agent-status"
	if role == "controller" {
		source = "wmeshd-controller-status"
	}
	if err := enc.Encode(map[string]any{"kind": "header", "schema": 1, "source": source,
		"kernel_boot_id": strings.TrimSpace(string(boot)), "interval_ms": interval.Milliseconds(),
		"status_path": statusPath, "role": role, "clock": "proc_uptime", "max_status_age_ms": maxAge.Milliseconds()}); err != nil {
		return err
	}
	start := time.Now()
	count := int(duration / interval)
	for i := 0; i < count; i++ {
		due := start.Add(time.Duration(i) * interval)
		if delay := time.Until(due); delay > 0 {
			time.Sleep(delay)
		}
		before := time.Now()
		upBefore, err := uptimeMS()
		if err != nil {
			return err
		}
		raw, readErr := os.ReadFile(statusPath)
		upAfter, err := uptimeMS()
		if err != nil || upAfter < upBefore {
			return errors.New("capture uptime bracket invalid")
		}
		after := time.Now()
		now := before.Add(after.Sub(before) / 2)
		row := captureStatus(raw, now, (upBefore+upAfter)/2,
			float64(now.Sub(due))/float64(time.Millisecond), i+1, maxAge, role)
		// /proc/uptime is centisecond rounded. The bracket includes status-file
		// read time, so later probe joins can reject ambiguous event boundaries.
		row.UptimeErrorMS = (upAfter-upBefore)/2 + 10
		if readErr != nil {
			row.Error, row.Status = "status_unavailable", nil
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
		if fileSize, err := file.Seek(0, os.SEEK_CUR); err != nil || fileSize+int64(writer.Buffered()) > maxBytes {
			return errors.New("capture byte bound reached")
		}
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	return file.Sync()
}

func main() {
	status := flag.String("status", "/tmp/wmesh-status.json", "atomic local wmeshd status file")
	role := flag.String("role", "agent", "expected status role: agent or controller")
	output := flag.String("output", "", "new 0600 JSONL output file")
	interval := flag.Duration("interval", 2*time.Second, "sample interval")
	duration := flag.Duration("duration", time.Hour, "bounded capture duration")
	maxAge := flag.Duration("max-age", 5*time.Second, "maximum agent status age")
	maxBytes := flag.Int64("max-bytes", 64<<20, "maximum output bytes")
	flag.Parse()
	if *output == "" {
		fmt.Fprintln(os.Stderr, "-output is required")
		os.Exit(2)
	}
	if err := run(*status, *output, *role, *interval, *duration, *maxAge, *maxBytes); err != nil {
		fmt.Fprintln(os.Stderr, "field-ai-capture:", err)
		os.Exit(1)
	}
}
