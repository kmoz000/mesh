//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const oldProcdJSON = `{"wmeshd":{"instances":{"instance1":{"running":true,"pid":4242,"command":["/usr/sbin/wmeshd","agent"]}}}}`
const lateProcdJSON = `{"wmeshd":{"instances":{"instance1":{"running":true,"pid":4243,"command":["/usr/sbin/cameshd","agent"]}}}}`

func TestProcdFenceRejectsQueuedLateRegistration(t *testing.T) {
	dir := t.TempDir()
	procRoot := filepath.Join(dir, "proc")
	for pid, exe := range map[string]string{"4242": "/usr/sbin/wmeshd"} {
		p := filepath.Join(procRoot, pid)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(exe, filepath.Join(p, "exe")); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(dir, "old.json")
	late := filepath.Join(dir, "late.json")
	if err := os.WriteFile(old, []byte(oldProcdJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(late, []byte(lateProcdJSON), 0600); err != nil {
		t.Fatal(err)
	}
	count := filepath.Join(dir, "count")
	ubus := filepath.Join(dir, "dummy-ubus")
	script := fmt.Sprintf("#!/bin/sh\nn=0; test ! -f %q || n=$(cat %q); n=$((n+1)); echo $n > %q; if test $n -lt 3; then cat %q; else cat %q; fi\n", count, count, count, old, late)
	if err := os.WriteFile(ubus, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	t.Setenv("CAMESHD_GUARD_TEST_PROC_ROOT", procRoot)
	t.Setenv("CAMESHD_GUARD_TEST_UBUS_BIN", ubus)
	err := fence(dir, "/usr/sbin/wmeshd", time.Second)
	if err == nil || !strings.Contains(err.Error(), "procd command") {
		t.Fatalf("late procd registration was accepted: %v", err)
	}
	if raw, err := os.ReadFile(count); err != nil || strings.TrimSpace(string(raw)) != "3" {
		t.Fatalf("fault occurred outside fence samples: count=%s err=%v", raw, err)
	}
}

func TestOutOfGroupDummyRegistrationFailsFence(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("dummy lab needs setsid utility")
	}
	dir := t.TempDir()
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	procRoot := filepath.Join(dir, "proc")
	if err := os.MkdirAll(filepath.Join(procRoot, "4242"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/sbin/wmeshd", filepath.Join(procRoot, "4242", "exe")); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "current.json")
	late := filepath.Join(dir, "late.json")
	marker := filepath.Join(dir, "late.marker")
	if err := os.WriteFile(current, []byte(oldProcdJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(late, []byte(lateProcdJSON), 0600); err != nil {
		t.Fatal(err)
	}
	ubus := filepath.Join(dir, "dummy-ubus")
	if err := os.WriteFile(ubus, []byte(fmt.Sprintf("#!/bin/sh\ncat %q\n", current)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAMESHD_GUARD_TEST_PROC_ROOT", procRoot)
	t.Setenv("CAMESHD_GUARD_TEST_UBUS_BIN", ubus)
	service := filepath.Join(dir, "dummy-service")
	// The detached child models a procd action outside the service script's
	// process group. The helper cancels the script at its deadline; the queued
	// out-of-group action still appears during the independent readback fence.
	script := fmt.Sprintf("#!/bin/sh\nsetsid sh -c 'sleep 3; echo late > %s; cp %s %s' </dev/null >/dev/null 2>&1 &\nsleep 8\n", marker, late, current)
	if err := os.WriteFile(service, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestGuardExecChild")
	cmd.Env = append(os.Environ(), "GUARD_EXEC_CHILD=1", "GUARD_EXEC_STATE="+dir,
		"GUARD_EXEC_SERVICE="+service, "GUARD_EXEC_DEADLINE="+strconv.FormatInt(time.Now().Unix()+2, 10))
	if err := cmd.Run(); err == nil {
		t.Fatal("timed-out dummy service succeeded")
	}
	if err := cancel(dir); err != nil {
		t.Fatalf("cancel timed-out group: %v", err)
	}
	err := fence(dir, "/usr/sbin/wmeshd", 4*time.Second)
	if err == nil || !strings.Contains(err.Error(), "procd command") {
		t.Fatalf("late out-of-group registration escaped fence: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("dummy late action did not execute")
	}
}

func TestProcdFenceAcceptsStableOldService(t *testing.T) {
	dir := t.TempDir()
	procRoot := filepath.Join(dir, "proc")
	if err := os.MkdirAll(filepath.Join(procRoot, "4242"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/sbin/wmeshd", filepath.Join(procRoot, "4242", "exe")); err != nil {
		t.Fatal(err)
	}
	ubus := filepath.Join(dir, "dummy-ubus")
	if err := os.WriteFile(ubus, []byte("#!/bin/sh\necho '"+oldProcdJSON+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	t.Setenv("CAMESHD_GUARD_TEST_PROC_ROOT", procRoot)
	t.Setenv("CAMESHD_GUARD_TEST_UBUS_BIN", ubus)
	if err := fence(dir, "/usr/sbin/wmeshd", time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestProcdFenceRejectsDuplicateOrMissingProcess(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "4242"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/sbin/wmeshd", filepath.Join(dir, "4242", "exe")); err != nil {
		t.Fatal(err)
	}
	if err := verifyProcd([]byte(oldProcdJSON), dir, "/usr/sbin/wmeshd"); err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(oldProcdJSON, `"instance1":`, `"instance2":{"running":true,"pid":4242,"command":["/usr/sbin/wmeshd"]},"instance1":`, 1)
	if err := verifyProcd([]byte(bad), dir, "/usr/sbin/wmeshd"); err == nil {
		t.Fatal("duplicate instance accepted")
	}
	if err := os.Remove(filepath.Join(dir, "4242", "exe")); err != nil {
		t.Fatal(err)
	}
	if err := verifyProcd([]byte(oldProcdJSON), dir, "/usr/sbin/wmeshd"); err == nil {
		t.Fatal("missing /proc executable accepted")
	}
}

func TestProcdFenceRejectsCommandAndEnvironmentDrift(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "4242"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/sbin/wmeshd", filepath.Join(dir, "4242", "exe")); err != nil {
		t.Fatal(err)
	}
	baselineJSON := `{"wmeshd":{"instances":{"instance1":{"running":true,"pid":4242,"command":["/usr/sbin/wmeshd","agent","-net","abc"],"env":{"WMESH_AP_MODE":"relay"},"respawn":{"threshold":3600}}}}}`
	baseline, err := parseProcdInstance([]byte(baselineJSON))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyProcdAgainst([]byte(baselineJSON), dir, "/usr/sbin/wmeshd", &baseline); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{
		strings.Replace(baselineJSON, `"abc"`, `"wrong"`, 1),
		strings.Replace(baselineJSON, `"relay"`, `"root"`, 1),
		strings.Replace(baselineJSON, `3600`, `5`, 1),
	} {
		if err := verifyProcdAgainst([]byte(changed), dir, "/usr/sbin/wmeshd", &baseline); err == nil {
			t.Fatal("changed procd definition accepted")
		}
	}
}

func TestDummyAbsentFenceDetectsThreeSecondLateSet(t *testing.T) {
	dir := t.TempDir()
	name := "cameshd-procd-trial-0123456789abcdef"
	state := filepath.Join(dir, "service.json")
	if err := os.WriteFile(state, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	ubus := filepath.Join(dir, "dummy-ubus")
	if err := os.WriteFile(ubus, []byte(fmt.Sprintf("#!/bin/sh\ncat %q\n", state)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	t.Setenv("CAMESHD_GUARD_TEST_UBUS_BIN", ubus)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(state, []byte(fmt.Sprintf(`{"%s":{"instances":{}}}`, name)), 0600)
	}()
	if err := fenceAbsent(name, time.Second); err == nil || !strings.Contains(err.Error(), "late dummy") {
		t.Fatalf("late dummy set escaped fence: %v", err)
	}
}

func TestDummyAbsentFenceCannotProveAfterWindow(t *testing.T) {
	dir := t.TempDir()
	name := "cameshd-procd-trial-0123456789abcdef"
	state := filepath.Join(dir, "service.json")
	if err := os.WriteFile(state, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	ubus := filepath.Join(dir, "dummy-ubus")
	if err := os.WriteFile(ubus, []byte(fmt.Sprintf("#!/bin/sh\ncat %q\n", state)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAMESHD_GUARD_TEST", "1")
	t.Setenv("CAMESHD_GUARD_TEST_UBUS_BIN", ubus)
	go func() {
		time.Sleep(1200 * time.Millisecond)
		_ = os.WriteFile(state, []byte(fmt.Sprintf(`{"%s":{"instances":{}}}`, name)), 0600)
	}()
	if err := fenceAbsent(name, time.Second); err != nil {
		t.Fatalf("fence should only attest its own window: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if raw, err := os.ReadFile(state); err != nil || string(raw) == "{}" {
		t.Fatal("after-window late set did not occur")
	}
}
