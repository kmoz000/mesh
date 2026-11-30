//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var trialOwnerUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type stationProvisionerLease struct {
	stage              string
	dir, receipt       os.FileInfo
	boot, owner, ticks string
	pid                int
	deadline           int64
}

func readLeaseValue(stage, key string) (string, error) {
	fd, e := syscall.Open(filepath.Join(stage, key), syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", e
	}
	f := os.NewFile(uintptr(fd), key)
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return "", errors.New("invalid private provisioner state")
	}
	b, e := io.ReadAll(io.LimitReader(f, 129))
	if e != nil || len(b) > 128 {
		return "", errors.New("invalid provisioner record length")
	}
	return strings.TrimSpace(string(b)), nil
}

func (l stationProvisionerLease) verify(now int64, reserve time.Duration) error {
	if l.deadline-now < int64((reserve+time.Second-1)/time.Second)+10 {
		return errors.New("station provisioner cleanup deadline too close")
	}
	d, e := os.Lstat(l.stage)
	if e != nil || !os.SameFile(l.dir, d) || d.Mode().Perm() != 0700 {
		return errors.New("station provisioner stage replaced")
	}
	f, e := os.Lstat(filepath.Join(l.stage, "station.json"))
	if e != nil || !os.SameFile(l.receipt, f) || f.Mode().Perm() != 0600 {
		return errors.New("station provisioner receipt changed")
	}
	if _, e := os.Lstat(filepath.Join(l.stage, "stop-station")); !os.IsNotExist(e) {
		return errors.New("station provisioner requested stop")
	}
	for name, want := range map[string]string{"boot_id": l.boot, "owner": l.owner, "watch.pid": strconv.Itoa(l.pid), "watch.start_ticks": l.ticks, "deadline": strconv.FormatInt(l.deadline, 10)} {
		got, e := readLeaseValue(l.stage, name)
		if e != nil || got != want {
			return errors.New("station provisioner lease changed")
		}
	}
	proc := filepath.Join("/proc", strconv.Itoa(l.pid))
	stat, e := os.ReadFile(filepath.Join(proc, "stat"))
	i := bytes.LastIndex(stat, []byte(") "))
	if e != nil || i < 0 {
		return errors.New("station provisioner watchdog absent")
	}
	fields := strings.Fields(string(stat[i+2:]))
	if len(fields) < 20 || fields[0] == "Z" || fields[19] != l.ticks {
		return errors.New("station provisioner watchdog replaced")
	}
	cmd, e := os.ReadFile(filepath.Join(proc, "cmdline"))
	if e != nil {
		return e
	}
	argv := strings.Split(strings.TrimSuffix(string(cmd), "\x00"), "\x00")
	n := len(argv)
	if n < 4 || argv[n-3] != filepath.Join(l.stage, "guard") || argv[n-2] != "watch" || argv[n-1] != l.owner {
		return errors.New("watchdog does not own this station lease")
	}
	return nil
}

func stationUptime() (int64, error) {
	var info syscall.Sysinfo_t
	err := syscall.Sysinfo(&info)
	return int64(info.Uptime), err
}

func monitorStationProvisioner(ctx context.Context, stage, spec, boot string, receipt os.FileInfo, duration time.Duration) (context.Context, func(), error) {
	if !filepath.IsAbs(stage) || stage != filepath.Clean(stage) || spec != filepath.Join(stage, "station.json") {
		return nil, nil, errors.New("provisioner requires the exact stage/station.json receipt")
	}
	d, e := os.Lstat(stage)
	if e != nil || !d.IsDir() || d.Mode().Perm() != 0700 || d.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, nil, errors.New("requires root-owned 0700 provisioner stage")
	}
	l := stationProvisionerLease{stage: stage, dir: d, receipt: receipt, boot: boot}
	if l.owner, e = readLeaseValue(stage, "owner"); e != nil || !trialOwnerUUID.MatchString(l.owner) {
		return nil, nil, errors.New("invalid provisioner owner UUID")
	}
	if l.ticks, e = readLeaseValue(stage, "watch.start_ticks"); e != nil {
		return nil, nil, e
	}
	p, e := readLeaseValue(stage, "watch.pid")
	if e != nil {
		return nil, nil, e
	}
	l.pid, e = strconv.Atoi(p)
	if e != nil || l.pid < 2 {
		return nil, nil, errors.New("invalid watchdog pid")
	}
	dead, e := readLeaseValue(stage, "deadline")
	if e != nil {
		return nil, nil, e
	}
	l.deadline, e = strconv.ParseInt(dead, 10, 64)
	if e != nil {
		return nil, nil, e
	}
	now, e := stationUptime()
	if e != nil {
		return nil, nil, e
	}
	if e := l.verify(now, duration); e != nil {
		return nil, nil, e
	}
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				u, e := stationUptime()
				if e == nil {
					e = l.verify(u, 0)
				}
				if e != nil {
					cancel(fmt.Errorf("station lease revoked: %w", e))
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(context.Canceled); <-done }, nil
}
