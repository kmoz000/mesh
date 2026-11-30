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
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type procdInstance struct {
	Running bool           `json:"running"`
	PID     int            `json:"pid"`
	Command []string       `json:"command"`
	Env     map[string]any `json:"env"`
	Respawn any            `json:"respawn"`
}

type procdService struct {
	Instances map[string]procdInstance `json:"instances"`
}

var dummyServiceName = regexp.MustCompile(`^cameshd-procd-trial-[0-9a-f]{16}$`)

// fenceAbsent is only for a disposable, token-derived dummy service. It
// exercises the same procd ubus readback during a controlled late-set lab.
func fenceAbsent(name string, duration time.Duration) error {
	if !dummyServiceName.MatchString(name) || duration < time.Second || duration > 30*time.Second {
		return errors.New("invalid dummy procd fence input")
	}
	ubus := "ubus"
	if os.Getenv("CAMESHD_GUARD_TEST") == "1" {
		if value := os.Getenv("CAMESHD_GUARD_TEST_UBUS_BIN"); value != "" {
			ubus = value
		}
	}
	deadline := time.Now().Add(duration)
	checks := 0
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, ubus, "call", "service", "list", fmt.Sprintf(`{"name":"%s","verbose":true}`, name)).Output()
		cancel()
		if err != nil {
			return fmt.Errorf("dummy procd ubus readback failed: %w", err)
		}
		var services map[string]json.RawMessage
		if err := json.Unmarshal(out, &services); err != nil {
			return fmt.Errorf("invalid dummy procd JSON: %w", err)
		}
		if len(services) != 0 {
			return errors.New("late dummy procd registration observed")
		}
		checks++
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if checks < 2 {
		return errors.New("dummy fence needs repeated readbacks")
	}
	return nil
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
	var baseline *procdInstance
	if raw, err := os.ReadFile(filepath.Join(state, "procd.baseline")); err == nil {
		instance, err := parseProcdInstance(raw)
		if err != nil || !instance.Running || len(instance.Command) == 0 || instance.Command[0] != expectedExe {
			return errors.New("invalid pretrial procd baseline")
		}
		baseline = &instance
	} else if os.Getenv("CAMESHD_GUARD_TEST") != "1" {
		return errors.New("pretrial procd baseline missing")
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
		if err := verifyProcdAgainst(out, procRoot, expectedExe, baseline); err != nil {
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
	return verifyProcdAgainst(raw, procRoot, expectedExe, nil)
}

func parseProcdInstance(raw []byte) (procdInstance, error) {
	if len(raw) < 20 || len(raw) > 1<<20 {
		return procdInstance{}, errors.New("invalid procd readback size")
	}
	var services map[string]procdService
	if err := json.Unmarshal(raw, &services); err != nil {
		return procdInstance{}, fmt.Errorf("invalid procd JSON: %w", err)
	}
	if len(services) != 1 {
		return procdInstance{}, errors.New("unexpected procd service set")
	}
	service, ok := services["wmeshd"]
	if !ok || len(service.Instances) != 1 {
		return procdInstance{}, errors.New("missing or duplicate wmeshd procd instance")
	}
	instance, ok := service.Instances["instance1"]
	if !ok {
		return procdInstance{}, errors.New("missing procd instance1")
	}
	return instance, nil
}

func verifyProcdAgainst(raw []byte, procRoot, expectedExe string, baseline *procdInstance) error {
	instance, err := parseProcdInstance(raw)
	if err != nil {
		return err
	}
	if !instance.Running || instance.PID <= 1 || len(instance.Command) == 0 || instance.Command[0] != expectedExe {
		return errors.New("procd command, PID or running state drift")
	}
	if baseline != nil && (!reflect.DeepEqual(instance.Command, baseline.Command) ||
		!reflect.DeepEqual(instance.Env, baseline.Env) || !reflect.DeepEqual(instance.Respawn, baseline.Respawn)) {
		return errors.New("procd command, environment or respawn drift")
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
