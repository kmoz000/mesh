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

	"wantasticmesh/internal/mloap"
)

type rootAPMLOSpec struct {
	BridgeAttachReceiptPath string               `json:"bridge_attach_receipt_path,omitempty"`
	PrivateBridge           *mloap.PrivateBridge `json:"private_bridge,omitempty"`
	ManifestPath            string               `json:"manifest_path"`
	SAEFile                 string               `json:"sae_file"`
	Profile                 mloap.Profile        `json:"profile"`
	Fallback                mloap.FallbackProbe  `json:"fallback"`
}

// rootAPMLOPreflight is deliberately read-only. The current QSDK VIF creator
// has no safe, dynamic receipt API; an operator must first provision the VIFs
// and install an exact owner manifest. This command reports the missing
// evidence and never starts a hostapd BSS.
func rootAPMLOPreflight(args []string) error {
	return rootAPMLO(args, "mlo-preflight")
}

func rootAPMLO(args []string, mode string) error {
	fs := flag.NewFlagSet("root-ap "+mode, flag.ContinueOnError)
	var mld string
	if mode == "mlo-lease" {
		fs.StringVar(&mld, "mld-if", "", "retained MLD parent interface")
	}
	duration := 45 * time.Second
	if mode == "mlo-trial" {
		fs.DurationVar(&duration, "duration", duration, "foreground trial duration (15s to 150s)")
	}
	path := fs.String("spec", "", "root-owned 0600 JSON trial spec")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if duration < 15*time.Second || duration > 150*time.Second {
		return errors.New("duration must be 15s to 150s")
	}
	if fs.NArg() != 0 || !filepath.IsAbs(*path) || os.Geteuid() != 0 {
		return errors.New("MLO operation requires root and -spec PATH")
	}
	st, err := os.Lstat(*path)
	if err != nil {
		return fmt.Errorf("spec: %w", err)
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() <= 0 || st.Size() > 8192 {
		return errors.New("spec must be a root-owned 0600 regular file of at most 8192 bytes")
	}
	b, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	var spec rootAPMLOSpec
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return fmt.Errorf("spec JSON: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("spec JSON must contain exactly one object")
	}
	if !filepath.IsAbs(spec.ManifestPath) || !filepath.IsAbs(spec.SAEFile) || (spec.PrivateBridge == nil) != (spec.Fallback.Bridge == spec.Profile.Bridge) {
		return errors.New("spec needs manifest_path, sae_file, and explicit private_bridge for a disjoint trial bridge")
	}
	if spec.Fallback.SysRoot != "" && spec.Fallback.SysRoot != "/sys/class/net" ||
		spec.Fallback.GlobalSocket != "" && spec.Fallback.GlobalSocket != "/var/run/hostapd/global" {
		return errors.New("preflight requires the kernel sysfs and QSDK hostapd control paths")
	}
	spec.Fallback.SysRoot = "/sys/class/net"
	spec.Fallback.GlobalSocket = "/var/run/hostapd/global"
	for _, l := range spec.Profile.Links {
		if l.Interface == spec.Fallback.Interface || l.Radio == spec.Fallback.Radio {
			return errors.New("fallback must use an independent interface and radio")
		}
	}
	if mode == "mlo-private-check" {
		if spec.PrivateBridge == nil {
			return errors.New("private bridge declaration required")
		}
		if err := spec.PrivateBridge.Verify(spec.Profile, spec.Fallback, true); err != nil {
			return err
		}
		return spec.Fallback.Verify()
	}
	secret, err := readRootAPSAEFile(spec.SAEFile)
	if err != nil {
		return fmt.Errorf("SAE file: %w", err)
	}
	defer clear(secret)
	if _, err := spec.Profile.Render(strings.TrimSpace(string(secret))); err != nil {
		return fmt.Errorf("profile and SAE: %w", err)
	}
	o := &mloap.LinuxOps{ManifestPath: spec.ManifestPath, BridgeAttachReceiptPath: spec.BridgeAttachReceiptPath, SysRoot: spec.Fallback.SysRoot,
		GlobalSocket: spec.Fallback.GlobalSocket, Fallback: spec.Fallback.Verify}
	if b := spec.PrivateBridge; b != nil {
		if !filepath.IsAbs(spec.BridgeAttachReceiptPath) || (mode == "mlo-lease" && mld != b.MLDInterface) {
			return errors.New("private bridge requires a guarded retained MLD lease")
		}
		o.PrivateBridgeIndex = b.IfIndex
		o.Fallback = func() error {
			if err := b.Verify(spec.Profile, spec.Fallback, false); err != nil {
				return err
			}
			return spec.Fallback.Verify()
		}
	}
	if mode == "mlo-lease" {
		if !filepath.IsAbs(spec.BridgeAttachReceiptPath) || mld == "" {
			return errors.New("retained MLO lease requires a guarded bridge receipt and -mld-if")
		}
		return mloap.AcquireRetainedBSSLease(o, spec.Profile, mld)
	}
	if err := o.VerifyFallback(); err != nil {
		return fmt.Errorf("independent fallback forwarding: %w", err)
	}
	fmt.Printf("mlo_fallback=verified interface=%s source=%s peer=%s\n", spec.Fallback.Interface, spec.Fallback.SourceIP, spec.Fallback.PeerIP)
	if err := o.VerifyCapabilities(spec.Profile); err != nil {
		return fmt.Errorf("owned VIF or EHT/MLD capability readback: %w", err)
	}
	for _, l := range spec.Profile.Links {
		if err := o.VerifyStopped(l); err != nil {
			return fmt.Errorf("MLO BSS already active on %s: %w", l.Interface, err)
		}
	}
	if mode == "mlo-trial" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer cancel()
		ctx, end := context.WithTimeout(ctx, duration)
		defer end()
		// Leave the detached guard time to take over if the foreground
		// worker is interrupted in an association check or cleanup.
		trial, err := mloap.Start(spec.Profile, strings.TrimSpace(string(secret)), time.Now(), duration+30*time.Second, o)
		if err != nil {
			return err
		}
		fmt.Printf("mlo_trial=started links=%d duration=%s\n", len(spec.Profile.Links), duration)
		return trial.Supervise(ctx, time.Second, func() error {
			_, err := fmt.Fprintln(os.Stdout, "mlo_trial=repaired")
			return err
		})
	}
	// The router can verify its local fallback, but it cannot see whether the
	// operator's host SSH path depends on the radio or overlay being changed.
	// Do not emit a bare 'ready' that could authorize a disruptive MLO trial.
	fmt.Printf("mlo_preflight=local_ready independent_host_management=unverified links=%d fallback=%s source=%s peer=%s\n",
		len(spec.Profile.Links), spec.Fallback.Interface, spec.Fallback.SourceIP, spec.Fallback.PeerIP)
	return nil
}
