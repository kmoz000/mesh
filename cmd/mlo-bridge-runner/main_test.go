package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTimeoutKillsProbeGrandchild(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "late")
	probe := filepath.Join(t.TempDir(), "probe.sh")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\n(sleep 1; echo late > '"+marker+"') &\nwait\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := run(100*time.Millisecond, probe); err == nil {
		t.Fatal("slow probe accepted")
	}
	time.Sleep(1300 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("grandchild survived timeout: %v", err)
	}
}

func TestSuccessfulParentCannotLeaveGrandchild(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "late")
	probe := filepath.Join(t.TempDir(), "probe.sh")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\n(sleep 1; echo late > '"+marker+"') &\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := run(500*time.Millisecond, probe); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1300 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("grandchild survived successful parent exit: %v", err)
	}
}
