//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type procdInstance struct {
	Running bool     `json:"running"`
	PID     int      `json:"pid"`
	Command []string `json:"command"`
}

type procdService struct {
	Instances map[string]procdInstance `json:"instances"`
}

// fence checks the independent procd manager, not the exit status of an init
// script. A queued late registration fails the trial if it appears in this
// window. No finite window proves an arbitrarily delayed external action;
// keep live rollout disabled until the target procd behavior is qualified.
func fence(state, expectedExe string, duration time.Duration) error {
	if !safeState(state) || expectedExe == "" || !filepath.IsAbs(expectedExe) ||
		(os.Getenv("CAMESHD_GUARD_TEST") != "1" && expectedExe != "/usr/sbin/wmeshd") {
		return errors.New("invalid procd fence inputs")
	}
	if duration < time.Second || duration > 30*time.Second {
		return errors.New("invalid procd fence duration")
	}
	procRoot := "/proc"
	ubus := "ubus"
	if os.Getenv("CAMESHD_GUARD_TEST") == "1" {
		if value := os.Getenv("CAMESHD_GUARD_TEST_PROC_ROOT"); value != "" {
			procRoot = value
		}
		if value := os.Getenv("CAMESHD_GUARD_TEST_UBUS_BIN"); value != "" {
			ubus = value
		}
	}
	deadline := time.Now().Add(duration)
	checks := 0
	for {
		if _, err := os.Stat(filepath.Join(state, recordName)); err == nil {
			return errors.New("restart group remains armed during procd fence")
		} else if !os.IsNotExist(err) {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, ubus, "call", "service", "list", `{"name":"wmeshd","verbose":true}`).Output()
		cancel()
		if err != nil {
			return fmt.Errorf("procd ubus readback failed: %w", err)
		}
		if err := verifyProcd(out, procRoot, expectedExe); err != nil {
			return err
		}
		checks++
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if checks < 2 {
		return errors.New("procd fence needs repeated readbacks")
	}
	return nil
}

func verifyProcd(raw []byte, procRoot, expectedExe string) error {
	if len(raw) < 20 || len(raw) > 1<<20 {
		return errors.New("invalid procd readback size")
	}
	var services map[string]procdService
	if err := json.Unmarshal(raw, &services); err != nil {
		return fmt.Errorf("invalid procd JSON: %w", err)
	}
	if len(services) != 1 {
		return errors.New("unexpected procd service set")
	}
	service, ok := services["wmeshd"]
	if !ok || len(service.Instances) != 1 {
		return errors.New("missing or duplicate wmeshd procd instance")
	}
	instance, ok := service.Instances["instance1"]
	if !ok || !instance.Running || instance.PID <= 1 || len(instance.Command) == 0 || instance.Command[0] != expectedExe {
		return errors.New("procd command, PID or running state drift")
	}
	procExe := filepath.Join(procRoot, strconv.Itoa(instance.PID), "exe")
	actual, err := os.Readlink(procExe)
	if err != nil || actual != expectedExe {
		return errors.New("procd PID executable mismatch")
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		exe, err := os.Readlink(filepath.Join(procRoot, entry.Name(), "exe"))
		if err != nil {
			continue
		}
		if strings.HasPrefix(exe, "/usr/sbin/cameshd") || exe == expectedExe && pid != instance.PID {
			return errors.New("late cameshd or duplicate old daemon process")
		}
	}
	return nil
}
