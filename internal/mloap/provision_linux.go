//go:build linux

package mloap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ProvisionOwnerManifest persists a creation receipt supplied by the
// controlled VIF provisioner. A retained BSS-only lease is rejected here.
// It never discovers or creates a VIF. The
// receipt must match the current boot and every live netdev before it is
// atomically installed at the configured private path. An existing manifest
// is never replaced, including one left by an earlier failed trial.
func ProvisionOwnerManifest(o *LinuxOps, p Profile, receipt OwnerManifest) error {
	if receipt.Scope != "" && receipt.Scope != "created" {
		return ErrLinuxOwnership
	}
	receipt.Scope = "created"
	return persistOwnerManifest(o, p, receipt)
}

func persistOwnerManifest(o *LinuxOps, p Profile, receipt OwnerManifest) error {
	if o == nil || o.ManifestPath == "" || !filepath.IsAbs(o.ManifestPath) ||
		os.Geteuid() != 0 || o.Fallback == nil {
		return ErrLinuxOwnership
	}
	parent := filepath.Dir(o.ManifestPath)
	st, err := os.Lstat(parent)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("mloap: manifest parent permissions: %w", ErrLinuxOwnership)
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return fmt.Errorf("mloap: manifest parent owner: %w", ErrLinuxOwnership)
	}
	if _, err := os.Lstat(o.ManifestPath); err == nil {
		return ErrLinuxOwnership
	} else if !os.IsNotExist(err) {
		return err
	}
	b, err := json.Marshal(receipt)
	if err != nil || len(b) > 4096 {
		return ErrLinuxOwnership
	}
	f, err := os.CreateTemp(parent, ".mlo-owner-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	probe := *o
	probe.ManifestPath = tmp
	if err := probe.VerifyOwned(p); err != nil {
		return fmt.Errorf("mloap: creation receipt readback: %w", err)
	}
	// Link creates the final name only if absent. Rename would overwrite a
	// newer ownership decision made by another local transaction.
	return os.Link(tmp, o.ManifestPath)
}
