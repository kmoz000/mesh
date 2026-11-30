// Field fixture: own only the direct private AP supervisor and its lifetime.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const stage = "/tmp/camesh-dual-wds24-ap"

func allowed() bool {
	for _, f := range []string{stage + "/stop", stage + "/state/closing"} {
		if _, err := os.Lstat(f); !os.IsNotExist(err) {
			return false
		}
	}
	b, e := os.ReadFile(stage + "/state/deadline")
	if e != nil {
		return false
	}
	limit, e := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if e != nil {
		return false
	}
	b, e = os.ReadFile("/proc/uptime")
	if e != nil {
		return false
	}
	fields := strings.Fields(string(b))
	if len(fields) != 2 {
		return false
	}
	now, e := strconv.ParseFloat(fields[0], 64)
	return e == nil && now < float64(limit) && float64(limit)-now <= 55
}

func run() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f, err := os.OpenFile(stage+"/state/hold.lock", os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	if !allowed() {
		return fmt.Errorf("trial window closed")
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(signals)
	cmd := exec.Command("/bin/sh", stage+"/wmeshd-root-ap")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "WMESH_ROOT_AP_BIN=" + stage + "/cameshd", "WMESH_ROOT_AP_RADIO=wifi0", "WMESH_ROOT_AP_BAND=2g", "WMESH_ROOT_AP_WIDTH_MHZ=20", "WMESH_ROOT_AP_CHANNEL=2", "WMESH_ROOT_AP_CENTER=2", "WMESH_ROOT_AP_IF=auto-ath", "WMESH_ROOT_AP_BRIDGE=br-c24w", "WMESH_ROOT_AP_MANAGE_ADDRESS=0", "WMESH_ROOT_AP_WDS=1", "WMESH_ROOT_AP_MULTI_AP=1", "WMESH_ROOT_AP_SSID=ca-wds24-up", "WMESH_ROOT_AP_SAE_FILE=" + stage + "/sae"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for allowed() {
		select {
		case err := <-done:
			return err
		case <-signals:
			goto finish
		case <-tick.C:
		}
	}
finish:
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case err := <-done:
		return err
	case <-time.After(6 * time.Second):
	}
	_ = cmd.Process.Kill()
	return <-done
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
