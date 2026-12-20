//go:build linux

// cameshd-guard-exec bounds one router-local service restart. It is staged in
// /tmp with the exact release artifact and never installed on overlay.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const recordName = "restart.group"

type owner struct {
	boot  string
	pid   int
	pgid  int
	start uint64
}

func main() {
	if (os.Geteuid() != 0 && os.Getenv("CAMESHD_GUARD_TEST") != "1") || len(os.Args) < 3 {
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		if len(os.Args) != 5 {
			os.Exit(2)
		}
		err = run(os.Args[2], os.Args[3], os.Args[4])
	case "cancel":
		if len(os.Args) != 3 {
			os.Exit(2)
		}
		err = cancel(os.Args[2])
	case "fence":
		if len(os.Args) != 5 {
			os.Exit(2)
		}
		seconds, parseErr := strconv.Atoi(os.Args[4])
		if parseErr != nil || seconds < 1 || seconds > 30 {
			os.Exit(2)
		}
		err = fence(os.Args[2], os.Args[3], time.Duration(seconds)*time.Second)
	case "fence-absent":
		if len(os.Args) != 4 {
			os.Exit(2)
		}
		seconds, parseErr := strconv.Atoi(os.Args[3])
		if parseErr != nil || seconds < 1 || seconds > 30 {
			os.Exit(2)
		}
		err = fenceAbsent(os.Args[2], time.Duration(seconds)*time.Second)
	default:
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cameshd-guard-exec:", err)
		os.Exit(1)
	}
}

func run(state, service, deadlineArg string) error {
	if !safeState(state) || !filepath.IsAbs(service) || service == "/" {
		return errors.New("invalid state or service path")
	}
	deadline, err := strconv.ParseInt(deadlineArg, 10, 64)
	if err != nil || deadline <= 0 {
		return errors.New("invalid uptime deadline")
	}
	remaining, err := timeUntil(deadline)
	if err != nil {
		return err
	}
	if remaining <= 0 {
		return errors.New("deadline expired")
	}
	if remaining > 20*time.Second {
		remaining = 20 * time.Second
	}
	// The guard invokes this binary as a child, so Setsid detaches its entire
	// restart tree from the SSH/guard session. Refuse to run if that fails.
	if _, err := syscall.Setsid(); err != nil {
		return fmt.Errorf("setsid: %w", err)
	}
	pid := os.Getpid()
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid != pid {
		return errors.New("restart group not isolated")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	group, start, _, err := procIdentity(pid)
	if err != nil || group != pid {
		return errors.New("restart process identity unavailable")
	}
	record := filepath.Join(state, recordName)
	done := filepath.Join(state, "restart.done")
	if err := os.Remove(done); err != nil && !os.IsNotExist(err) {
		return err
	}
	identity := owner{strings.TrimSpace(string(boot)), pid, pgid, start}
	if err := writeOwner(record, identity); err != nil {
		return err
	}
	// A watchdog can cancel this exact group even if the host or guard process
	// dies. This timer is independent of the SSH session and its shell.
	timer := time.AfterFunc(remaining, func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	defer timer.Stop()
	log, err := os.OpenFile(filepath.Join(state, "restart.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(service, "restart")
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		return err
	}
	err = cmd.Wait()
	// A service script that returns while descendants remain is not a completed
	// restart. Kill same-group descendants before reporting success to the guard.
	if cleanupDescendants(pgid, pid) != nil {
		return errors.New("restart left active descendants")
	}
	if err != nil {
		return fmt.Errorf("service restart: %w", err)
	}
	// The receipt is durable before the group record disappears. A router-local
	// guard can distinguish successful completion from a launch that never ran.
	if err := writeOwner(done, identity); err != nil {
		return err
	}
	if err := os.Remove(record); err != nil {
		return err
	}
	return nil
}

func cancel(state string) error {
	if !safeState(state) {
		return errors.New("invalid state path")
	}
	path := filepath.Join(state, recordName)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var got owner
	if _, err := fmt.Sscanf(string(raw), "%s %d %d %d", &got.boot, &got.pid, &got.pgid, &got.start); err != nil {
		return errors.New("invalid restart group record")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || got.boot != strings.TrimSpace(string(boot)) || got.pid <= 1 || got.pgid != got.pid {
		return errors.New("restart group identity mismatch")
	}
	group, start, stateCode, err := procIdentity(got.pid)
	if os.IsNotExist(err) {
		// A process group holds its PGID until its last member exits. If the
		// original leader PID is absent but the group remains, its descendants
		// still own that PGID. A reused leader PID is rejected below instead.
		if !groupHasLive(got.pgid) {
			return os.Remove(path)
		}
		if err := syscall.Kill(-got.pgid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return err
		}
		return waitGroupGone(got.pgid, path)
	}
	if err != nil || group != got.pgid || start != got.start {
		return errors.New("restart group owner changed")
	}
	if stateCode != 'Z' && stateCode != 'X' {
		if err := syscall.Kill(-got.pgid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return err
		}
	}
	return waitGroupGone(got.pgid, path)
}

func waitGroupGone(pgid int, path string) error {
	for i := 0; i < 30; i++ {
		if !groupHasLive(pgid) {
			return os.Remove(path)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("restart group remained live after cancellation")
}

func safeState(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.Contains(path, "..") {
		return false
	}
	if os.Getenv("CAMESHD_GUARD_TEST") == "1" {
		return true
	}
	if filepath.Base(path) == "state" {
		trial := filepath.Base(filepath.Dir(path))
		if filepath.Dir(filepath.Dir(path)) != "/tmp" || !strings.HasPrefix(trial, "cameshd-procd-dummy-") || len(trial) != len("cameshd-procd-dummy-")+16 {
			return false
		}
		for _, c := range trial[len("cameshd-procd-dummy-"):] {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return false
			}
		}
		return true
	}
	base := filepath.Base(path)
	prefix := "cameshd-rollout-"
	if !strings.HasPrefix(base, prefix) || len(base) != len(prefix)+16 || filepath.Dir(path) != "/root" {
		return false
	}
	for _, c := range base[len(prefix):] {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func timeUntil(deadline int64) (time.Duration, error) {
	if os.Getenv("CAMESHD_GUARD_TEST") == "1" {
		return time.Until(time.Unix(deadline, 0)), nil
	}
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 1 {
		return 0, errors.New("invalid proc uptime")
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(float64(time.Second) * (float64(deadline) - seconds)), nil
}

func writeOwner(path string, o owner) error {
	tmp := path + ".new."
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s %d %d %d\n", o.boot, o.pid, o.pgid, o.start)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func procIdentity(pid int) (group int, start uint64, state byte, err error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, 0, err
	}
	closeParen := strings.LastIndexByte(string(raw), ')')
	if closeParen < 0 {
		return 0, 0, 0, errors.New("invalid proc stat")
	}
	f := strings.Fields(string(raw[closeParen+1:]))
	if len(f) < 20 {
		return 0, 0, 0, errors.New("short proc stat")
	}
	group, err = strconv.Atoi(f[2])
	if err != nil {
		return 0, 0, 0, err
	}
	start, err = strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return 0, 0, 0, err
	}
	return group, start, f[0][0], nil
}

func groupHasLive(group int) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		pgid, _, state, err := procIdentity(pid)
		if err == nil && pgid == group && state != 'Z' && state != 'X' {
			return true
		}
	}
	return false
}

func cleanupDescendants(group, self int) error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	found := false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		pgid, _, state, err := procIdentity(pid)
		if err == nil && pgid == group && state != 'Z' && state != 'X' {
			found = true
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	for i := 0; i < 30; i++ {
		live := false
		entries, err = os.ReadDir("/proc")
		if err != nil {
			return err
		}
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil || pid == self {
				continue
			}
			pgid, _, state, err := procIdentity(pid)
			if err == nil && pgid == group && state != 'Z' && state != 'X' {
				live = true
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		if !live {
			if found {
				return errors.New("restart left descendants after service exit")
			}
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("restart descendants remained live")
}
