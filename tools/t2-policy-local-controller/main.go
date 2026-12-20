// t2-policy-local-controller runs a bounded, router-local test-flow selector.
// It never changes base routes, carrier, interfaces, radios or production config.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type sample struct {
	UTC          string  `json:"utc"`
	ElapsedMS    int64   `json:"elapsed_ms"`
	Role         string  `json:"role"`
	Selected     string  `json:"selected"`
	WiredHealthy bool    `json:"wired_healthy"`
	ProbeMS      float64 `json:"probe_ms"`
	Misses       int     `json:"misses"`
	Stable       int     `json:"stable"`
	Action       string  `json:"action,omitempty"`
	Error        string  `json:"error,omitempty"`
}

func validToken(token string) bool {
	if len(token) != 16 {
		return false
	}
	for _, ch := range token {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			return false
		}
	}
	return true
}

func wiredEndpoint(role string) (source, dest string, err error) {
	switch role {
	case "root":
		return "198.18.254.4", "198.18.254.2:5201", nil
	case "relay":
		return "198.18.254.3", "198.18.254.1:5201", nil
	default:
		return "", "", errors.New("invalid role")
	}
}

func connect(source, dest string) (bool, float64, error) {
	began := time.Now()
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}, Timeout: 100 * time.Millisecond}
	conn, err := d.Dial("tcp4", dest)
	elapsed := float64(time.Since(began).Microseconds()) / 1000
	if err != nil {
		return false, elapsed, err
	}
	_ = conn.Close()
	return true, elapsed, nil
}

func switchPath(guard, role, token, target string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sh", guard, "switch", role, token, target).CombinedOutput()
	if err != nil {
		return fmt.Errorf("switch %s: %w: %s", target, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func main() {
	role := flag.String("role", "", "root or relay")
	token := flag.String("token", "", "exact 16-hex trial token")
	seconds := flag.Int("seconds", 70, "bounded runtime")
	flag.Parse()
	source, dest, err := wiredEndpoint(*role)
	if err != nil || !validToken(*token) || *seconds < 10 || *seconds > 120 {
		fmt.Fprintln(os.Stderr, "invalid role, token or duration")
		os.Exit(2)
	}
	guard := filepath.Join("/tmp", "wmesh-policy-"+*token, "guard.sh")
	if _, err := os.Stat(guard); err != nil {
		fmt.Fprintln(os.Stderr, "guard missing")
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	began := time.Now()
	selected, misses, stable := "wired", 0, 0
	for n := 0; n < *seconds*2; n++ {
		if delay := time.Until(began.Add(time.Duration(n) * 500 * time.Millisecond)); delay > 0 {
			time.Sleep(delay)
		}
		healthy, elapsed, probeErr := connect(source, dest)
		row := sample{UTC: time.Now().UTC().Format(time.RFC3339Nano),
			ElapsedMS: time.Since(began).Milliseconds(), Role: *role, Selected: selected,
			WiredHealthy: healthy, ProbeMS: elapsed}
		if selected == "wired" {
			if healthy {
				misses = 0
			} else {
				misses++
			}
			if misses >= 2 {
				if err := switchPath(guard, *role, *token, "radio"); err != nil {
					row.Error = err.Error()
				} else {
					selected, misses, stable = "radio", 0, 0
					row.Action = "radio"
				}
			}
		} else {
			if healthy {
				stable++
			} else {
				stable = 0
			}
			if stable >= 4 {
				if err := switchPath(guard, *role, *token, "wired"); err != nil {
					row.Error = err.Error()
				} else {
					selected, misses, stable = "wired", 0, 0
					row.Action = "wired"
				}
			}
		}
		row.Selected, row.Misses, row.Stable = selected, misses, stable
		if probeErr != nil && row.Error == "" {
			row.Error = probeErr.Error()
		}
		if err := enc.Encode(row); err != nil {
			os.Exit(1)
		}
	}
	if selected != "wired" {
		if err := switchPath(guard, *role, *token, "wired"); err != nil {
			fmt.Fprintln(os.Stderr, "final wired restore:", err)
			os.Exit(1)
		}
	}
}
