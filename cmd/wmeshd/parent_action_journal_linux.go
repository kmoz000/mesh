//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"wantasticmesh/internal/backhaul"
)

func journalUptime() (time.Duration, error) {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0, errors.New("empty kernel uptime")
	}
	return time.ParseDuration(fields[0] + "s")
}

// A slow diagnostic consumer cannot delay association, rollback or commit.
// Each publication is self-contained. The boot, epoch and sequence watermark
// allow missed publications and process restarts to be recognized offline.
func publishParentActions(j *backhaul.ParentActionJournal, out io.Writer) func() {
	stop := make(chan struct{})
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		encoder := json.NewEncoder(out)
		for {
			if err := encoder.Encode(j.Snapshot()); err != nil {
				return
			}
			select {
			case <-stop:
				return
			case <-j.Changes():
			case <-tick.C:
			}
		}
	}()
	return func() { close(stop) }
}
