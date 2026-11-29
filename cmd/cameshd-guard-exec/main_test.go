//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestGuardExecChild(t *testing.T) {
	if os.Getenv("GUARD_EXEC_CHILD") != "1" {
		return
	}
	err := run(os.Getenv("GUARD_EXEC_STATE"), os.Getenv("GUARD_EXEC_SERVICE"), os.Getenv("GUARD_EXEC_DEADLINE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestDummyStatePathIsExact(t *testing.T) {
	t.Setenv("CAMESHD_GUARD_TEST", "0")
	if !safeState("/tmp/cameshd-procd-dummy-0123456789abcdef/state") {
		t.Fatal("exact dummy state path rejected")
	}
	for _, path := range []string{
		"/tmp/cameshd-procd-dummy-0123456789abcdeg/state",
		"/tmp/cameshd-procd-dummy-0123456789abcdef/child",
		"/tmp/cameshd-procd-dummy-0123456789abcdef",
		"/root/cameshd-procd-dummy-0123456789abcdef/state",
		"/tmp/cameshd-procd-dummy-0123456789abcde/state",
	} {
		if safeState(path) {
			t.Fatalf("accepted unsafe dummy state path %q", path)
		}
	}
}

func TestCompletedRunWritesOwnerReceipt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	service := filepath.Join(dir, "service")
	if err := os.WriteFile(service, []byte("#!/bin/sh\nsleep 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestGuardExecChild")
	cmd.Env = append(os.Environ(), "GUARD_EXEC_CHILD=1", "GUARD_EXEC_STATE="+dir,
		"GUARD_EXEC_SERVICE="+service, "GUARD_EXEC_DEADLINE="+strconv.FormatInt(time.Now().Unix()+10, 10))
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, recordName)); !os.IsNotExist(err) {
		t.Fatalf("completed group record remains: %v", err)
	}
	receipt, err := os.ReadFile(filepath.Join(dir, "restart.done"))
	if err != nil || len(bytes.Fields(receipt)) != 4 {
		t.Fatalf("missing completion identity receipt: %q %v", receipt, err)
	}
}

func TestTimedOutRestartKillsDelayedChild(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	late := filepath.Join(dir, "late")
	started := filepath.Join(dir, "started")
	service := filepath.Join(dir, "service")
	script := fmt.Sprintf("#!/bin/sh\necho started > %q\n(sleep 3; echo late > %q) &\nsleep 8\n", started, late)
	if err := os.WriteFile(service, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Unix() + 2
	cmd := exec.Command(os.Args[0], "-test.run=TestGuardExecChild")
	cmd.Env = append(os.Environ(), "GUARD_EXEC_CHILD=1", "GUARD_EXEC_STATE="+dir,
		"GUARD_EXEC_SERVICE="+service, "GUARD_EXEC_DEADLINE="+strconv.FormatInt(deadline, 10))
	if err := cmd.Run(); err == nil {
		t.Fatal("timed-out restart succeeded")
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(late); !os.IsNotExist(err) {
		t.Fatalf("delayed child survived timeout: %v", err)
	}
	if err := cancel(dir); err != nil {
		t.Fatalf("cancel stale record: %v", err)
	}
}

func TestReturnedServiceWithBackgroundChildIsRejected(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	late := filepath.Join(dir, "late")
	service := filepath.Join(dir, "service")
	script := fmt.Sprintf("#!/bin/sh\n(sleep 2; echo late > %q) &\nexit 0\n", late)
	if err := os.WriteFile(service, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Unix() + 10
	cmd := exec.Command(os.Args[0], "-test.run=TestGuardExecChild")
	cmd.Env = append(os.Environ(), "GUARD_EXEC_CHILD=1", "GUARD_EXEC_STATE="+dir,
		"GUARD_EXEC_SERVICE="+service, "GUARD_EXEC_DEADLINE="+strconv.FormatInt(deadline, 10))
	if err := cmd.Run(); err == nil {
		t.Fatal("restart with background child succeeded")
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(late); !os.IsNotExist(err) {
		t.Fatalf("background child survived return: %v", err)
	}
	if err := cancel(dir); err != nil {
		t.Fatalf("cancel stale record: %v", err)
	}
}

func TestWatchdogCancelsAfterRestartHelperDies(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	late := filepath.Join(dir, "late")
	started := filepath.Join(dir, "started")
	service := filepath.Join(dir, "service")
	script := fmt.Sprintf("#!/bin/sh\necho started > %q\n(sleep 3; echo late > %q) &\nsleep 8\n", started, late)
	if err := os.WriteFile(service, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Unix() + 10
	cmd := exec.Command(os.Args[0], "-test.run=TestGuardExecChild")
	cmd.Env = append(os.Environ(), "GUARD_EXEC_CHILD=1", "GUARD_EXEC_STATE="+dir,
		"GUARD_EXEC_SERVICE="+service, "GUARD_EXEC_DEADLINE="+strconv.FormatInt(deadline, 10))
	var childOutput bytes.Buffer
	cmd.Stdout, cmd.Stderr = &childOutput, &childOutput
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ownerPath := filepath.Join(dir, recordName)
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(ownerPath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(ownerPath); err != nil {
		_ = cmd.Wait()
		t.Fatalf("restart owner was not recorded: %s", childOutput.String())
	}
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatal("service did not spawn delayed child")
	}
	// Simulate the host shell killing its immediate helper while the service
	// child remains. The detached router watchdog uses the durable group owner.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := cancel(dir); err != nil {
		t.Fatalf("watchdog cancel: %v", err)
	}
	time.Sleep(3500 * time.Millisecond)
	if _, err := os.Stat(late); !os.IsNotExist(err) {
		t.Fatalf("late child survived helper death: %v", err)
	}
}
