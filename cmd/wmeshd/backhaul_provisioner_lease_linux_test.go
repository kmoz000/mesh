//go:build linux

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestStationProvisionerDeadlineAndRevocation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("fixture needs root-owned private stage")
	}
	stage := t.TempDir()
	if err := os.Chmod(stage, 0700); err != nil {
		t.Fatal(err)
	}
	const owner = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(stage, name), []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("owner", owner)
	write("boot_id", "current")
	write("station.json", "{}")
	write("guard", "while :;do sleep 0.1;done")
	watch := exec.Command("sh", filepath.Join(stage, "guard"), "watch", owner)
	if e := watch.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { watch.Process.Kill(); watch.Wait() }()
	pid := strconv.Itoa(watch.Process.Pid)
	raw, e := os.ReadFile("/proc/" + pid + "/stat")
	if e != nil {
		t.Fatal(e)
	}
	fields := strings.Fields(string(raw[strings.LastIndex(string(raw), ") ")+2:]))
	write("watch.start_ticks", fields[19])
	write("watch.pid", pid)
	spec := filepath.Join(stage, "station.json")
	st, e := os.Stat(spec)
	if e != nil {
		t.Fatal(e)
	}
	now, e := stationUptime()
	if e != nil {
		t.Fatal(e)
	}
	write("deadline", strconv.FormatInt(now+14, 10))
	if _, _, e := monitorStationProvisioner(context.Background(), stage, spec, "current", st, 5*time.Second); e == nil {
		t.Fatal("accepted too-short owner lease")
	}
	write("deadline", strconv.FormatInt(now+80, 10))
	ctx, stop, e := monitorStationProvisioner(context.Background(), stage, spec, "current", st, 10*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	write("stop-station", "")
	select {
	case <-ctx.Done():
		if !strings.Contains(context.Cause(ctx).Error(), "requested stop") {
			t.Fatal(context.Cause(ctx))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("owner stop ignored")
	}
	if e := os.Remove(filepath.Join(stage, "stop-station")); e != nil {
		t.Fatal(e)
	}
	write("watch.start_ticks", "123")
	if _, _, e := monitorStationProvisioner(context.Background(), stage, spec, "current", st, 5*time.Second); e == nil {
		t.Fatal("accepted reused watchdog PID")
	}
}
