//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"wantasticmesh/internal/mloap"
)

type rootAPMLOSpec struct {
	ManifestPath string              `json:"manifest_path"`
	SAEFile      string              `json:"sae_file"`
	Profile      mloap.Profile       `json:"profile"`
	Fallback     mloap.FallbackProbe `json:"fallback"`
}

// rootAPMLOPreflight is deliberately read-only. The current QSDK VIF creator
// has no safe, dynamic receipt API; an operator must first provision the VIFs
// and install an exact owner manifest. This command reports the missing
// evidence and never starts a hostapd BSS.
func rootAPMLOPreflight(args []string) error {
	fs := flag.NewFlagSet("root-ap mlo-preflight", flag.ContinueOnError)
	path := fs.String("spec", "", "root-owned 0600 JSON trial spec")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || !filepath.IsAbs(*path) || os.Geteuid() != 0 {
		return errors.New("mlo-preflight requires root and -spec PATH")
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
	if !filepath.IsAbs(spec.ManifestPath) || !filepath.IsAbs(spec.SAEFile) || spec.Fallback.Bridge != spec.Profile.Bridge {
		return errors.New("spec needs manifest_path, sae_file, and a fallback on the profile bridge")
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
	secret, err := readRootAPSAEFile(spec.SAEFile)
	if err != nil {
		return fmt.Errorf("SAE file: %w", err)
	}
	defer clear(secret)
	if _, err := spec.Profile.Render(strings.TrimSpace(string(secret))); err != nil {
		return fmt.Errorf("profile and SAE: %w", err)
	}
	o := &mloap.LinuxOps{ManifestPath: spec.ManifestPath, SysRoot: spec.Fallback.SysRoot,
		GlobalSocket: spec.Fallback.GlobalSocket, Fallback: spec.Fallback.Verify}
	if err := o.VerifyCapabilities(spec.Profile); err != nil {
		return fmt.Errorf("owned VIF or EHT/MLD capability readback: %w", err)
	}
	if err := o.VerifyFallback(); err != nil {
		return fmt.Errorf("independent fallback forwarding: %w", err)
	}
	for _, l := range spec.Profile.Links {
		if err := o.VerifyStopped(l); err != nil {
			return fmt.Errorf("MLO BSS already active on %s: %w", l.Interface, err)
		}
	}
	// The router can verify its local fallback, but it cannot see whether the
	// operator's host SSH path depends on the radio or overlay being changed.
	// Do not emit a bare 'ready' that could authorize a disruptive MLO trial.
	fmt.Printf("mlo_preflight=local_ready independent_host_management=unverified links=%d fallback=%s source=%s peer=%s\n",
		len(spec.Profile.Links), spec.Fallback.Interface, spec.Fallback.SourceIP, spec.Fallback.PeerIP)
	return nil
}
