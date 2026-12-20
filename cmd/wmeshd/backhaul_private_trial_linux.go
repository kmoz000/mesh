//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/backhaul"
)

func backhaulPrivateStationTrial(args []string) error {
	fs := flag.NewFlagSet("backhaul mlo-station-trial", flag.ContinueOnError)
	spec := fs.String("spec", "", "private root-owned station provisioner receipt")
	check := fs.Bool("check", false, "verify retained identities, vacancy and fallback only")
	stage := fs.String("provisioner-stage", "", "bind the session to a private station provisioner watchdog")
	survivor := fs.String("observe-survivor", "", "after full association, monitor this specific surviving member during a partner fault")
	duration := fs.Duration("duration", 45*time.Second, "bounded station session (5s–120s)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *check && *survivor != "" {
		return errors.New("-observe-survivor applies only to the bounded live station trial")
	}
	if fs.NArg() != 0 || os.Geteuid() != 0 || !filepath.IsAbs(*spec) || *duration < 5*time.Second || *duration > 120*time.Second {
		return errors.New("requires root, absolute -spec and 5s–120s duration")
	}
	fd, err := syscall.Open(*spec, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "MLO station receipt")
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Size() < 1 || st.Size() > 8192 {
		return errors.New("invalid private station receipt")
	}
	b, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(b) > 8192 {
		return errors.New("could not read bounded receipt")
	}
	var receipt backhaul.StationTrialReceipt
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&receipt); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing data in station receipt")
	}
	if !filepath.IsAbs(receipt.SAEFile) {
		return errors.New("requires absolute SAE file")
	}
	secret, err := readRootAPSAEFile(receipt.SAEFile)
	if err != nil {
		return err
	}
	defer clear(secret)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	ctx, end := context.WithTimeout(ctx, *duration)
	defer end()
	if *stage != "" {
		reserve := *duration
		if *check {
			reserve = 0
		}
		child, stop, e := monitorStationProvisioner(ctx, *stage, *spec, receipt.Boot, st, reserve)
		if e != nil {
			return e
		}
		ctx = child
		defer stop()
	}
	if *check {
		if err := receipt.CheckStationTrial(ctx); err != nil {
			return err
		}
		fmt.Println("mlo_station_preflight=passed members=2")
		return nil
	}
	err = backhaul.RunStationTrial(ctx, receipt, strings.TrimSpace(string(secret)), *survivor, os.Stdout)
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
		return errors.Join(err, cause)
	}
	return err
}
