// Field fixture: own only the direct private AP supervisor and its lifetime.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const singleStage = "/tmp/camesh-dual-wds24-ap"
const splitStage = "/tmp/camesh-split-wds-ap"

func leafTrial(stage string) bool {
	if stage != splitStage {
		return false
	}
	st, err := os.Lstat(stage + "/front-service")
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return false
	}
	b, err := os.ReadFile(stage + "/front-service")
	return err == nil && string(b) == "1\n"
}

func allowed(stage string) bool {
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
	bound := 55.0
	if leafTrial(stage) {
		bound = 103
	}
	return e == nil && now < float64(limit) && float64(limit)-now <= bound
}

func run() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	stage := filepath.Dir(os.Args[0])
	if stage != singleStage && stage != splitStage {
		return fmt.Errorf("unexpected AP owner directory")
	}
	lock, radio, band, width, channel, center, ssid := "hold.lock", "wifi0", "2g", "20", "2", "2", "ca-wds24-up"
	if stage == splitStage {
		ssid = "ca-split-wds"
		if len(os.Args) == 2 && os.Args[1] == "5g" {
			lock, radio, band, width, channel, center = "hold5.lock", "wifi1", "5g", "80", "149", "155"
		} else if len(os.Args) != 1 {
			return fmt.Errorf("unknown AP owner role")
		}
	} else if len(os.Args) != 1 {
		return fmt.Errorf("unexpected AP owner role")
	}
	f, err := os.OpenFile(stage+"/state/"+lock, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	if !allowed(stage) {
		return fmt.Errorf("trial window closed")
	}
	if stage == splitStage && band == "2g" {
		endpoint, err := startPeerEndpoint(stage)
		if err != nil {
			return err
		}
		defer func() { endpoint.Process.Kill(); endpoint.Wait() }()
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(signals)
	cmd := exec.Command("/bin/sh", stage+"/wmeshd-root-ap")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "WMESH_ROOT_AP_BIN=" + stage + "/cameshd", "WMESH_ROOT_AP_RADIO=" + radio, "WMESH_ROOT_AP_BAND=" + band, "WMESH_ROOT_AP_WIDTH_MHZ=" + width, "WMESH_ROOT_AP_CHANNEL=" + channel, "WMESH_ROOT_AP_CENTER=" + center, "WMESH_ROOT_AP_IF=auto-ath", "WMESH_ROOT_AP_BRIDGE=br-c24w", "WMESH_ROOT_AP_MANAGE_ADDRESS=0", "WMESH_ROOT_AP_WDS=1", "WMESH_ROOT_AP_MULTI_AP=1", "WMESH_ROOT_AP_SSID=" + ssid, "WMESH_ROOT_AP_SAE_FILE=" + stage + "/sae"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for allowed(stage) {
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
