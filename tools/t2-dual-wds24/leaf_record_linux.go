package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func recordingEnabled() (bool, error) {
	val, err := privateValue(leafStage + "/record-handoff")
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || val != "1" {
		return false, errors.New("invalid handoff recorder grant")
	}
	f, err := os.Lstat(leafStage + "/leaf-probe")
	if err != nil {
		return false, err
	}
	stat, ok := f.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !f.Mode().IsRegular() || f.Mode().Perm() != 0700 {
		return false, errors.New("invalid staged leaf probe")
	}
	return true, nil
}

func markHandoff(name string) error {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	now, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return err
	}
	fields := strings.Fields(string(now))
	if len(fields) != 2 {
		return errors.New("invalid kernel uptime")
	}
	return leafPublish(name, strings.TrimSpace(string(boot))+" "+fields[0])
}

// This child already owns the throwaway endpoint network namespace. Keep it
// alive after recording, since deleting it also deletes the forwarded veth.
func recordEndpoint() error {
	if len(os.Args) != 3 || os.Args[0] != leafStage+"/leaf-hold" || strconv.Itoa(os.Getppid()) != os.Args[2] {
		return errors.New("incorrect leaf endpoint parent")
	}
	enabled, err := recordingEnabled()
	if err != nil || !enabled {
		return errors.New("handoff recorder disabled")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	end := time.Now().Add(60 * time.Second)
	for {
		val, err := privateValue(leafDir + "/probe-request")
		if err == nil && val == "1" {
			break
		}
		if !os.IsNotExist(err) || time.Now().After(end) {
			return errors.New("handoff recording request unavailable")
		}
		time.Sleep(50 * time.Millisecond)
	}
	tmp := leafDir + "/handoff.partial"
	cmd := exec.Command(leafStage+"/leaf-probe", "-source", "198.18.56.2", "-target", "198.18.56.1", "-interface", "ca-behind", "-interval", "50ms", "-duration", "8s", "-wait", "500ms", "-output", tmp)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := leafPublish("probe-armed", strconv.Itoa(cmd.Process.Pid)); err != nil {
		stopChild(cmd)
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("leaf probes: %w", err)
	}
	if err := os.Link(tmp, leafDir+"/handoff.json"); err != nil {
		return err
	}
	if err := os.Remove(tmp); err != nil {
		return err
	}
	time.Sleep(time.Until(end))
	return nil
}
