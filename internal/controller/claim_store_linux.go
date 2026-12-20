//go:build linux

package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"wantasticmesh/internal/wmproto"
)

// FileClaimStore is a root-owned durable ledger. Use a real, non-symlinked
// persistent directory; never point it at /tmp or a writable shared path.
type FileClaimStore struct{ Path string }

func secureClaimDir(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return ErrClaimStore
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return ErrClaimStore
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return ErrClaimStore
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return ErrClaimStore
	}
	return nil
}

func trustedClaimFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 ||
		info.Mode().Perm()&0077 != 0 {
		return ErrClaimStore
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return ErrClaimStore
	}
	return nil
}

func (s FileClaimStore) Load() (ClaimSnapshot, bool, error) {
	if err := secureClaimDir(filepath.Dir(s.Path)); err != nil {
		return ClaimSnapshot{}, false, err
	}
	fd, err := syscall.Open(s.Path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return ClaimSnapshot{}, false, nil
	}
	if err != nil {
		return ClaimSnapshot{}, false, err
	}
	f := os.NewFile(uintptr(fd), s.Path)
	defer f.Close()
	if err := trustedClaimFile(f); err != nil {
		return ClaimSnapshot{}, false, err
	}
	dec := json.NewDecoder(io.LimitReader(f, 16385))
	dec.DisallowUnknownFields()
	var snap ClaimSnapshot
	if err := dec.Decode(&snap); err != nil {
		return ClaimSnapshot{}, false, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return ClaimSnapshot{}, false, ErrClaimStore
	}
	return snap, true, nil
}

func (s FileClaimStore) CompareAndSwap(expected ClaimSnapshot, next ClaimSnapshot) error {
	dir := filepath.Dir(s.Path)
	if err := secureClaimDir(dir); err != nil {
		return err
	}
	if next.Revision != expected.Revision+1 || next.Schema != 1 ||
		next.Controller == (wmproto.NodeID{}) || next.Network == (wmproto.NetworkID{}) ||
		len(next.Claims) > MaxAgents {
		return ErrClaimStore
	}
	lockPath := s.Path + ".lock"
	fd, err := syscall.Open(lockPath, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	lock := os.NewFile(uintptr(fd), lockPath)
	defer lock.Close()
	if err := trustedClaimFile(lock); err != nil {
		return err
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(fd, syscall.LOCK_UN)
	current, exists, err := s.Load()
	if err != nil {
		return err
	}
	if expected.Revision == 0 {
		if exists {
			return ErrClaimStore
		}
	} else if !exists || !sameClaimSnapshot(current, expected) ||
		current.Controller != next.Controller || current.Network != next.Network {
		return ErrClaimStore
	}
	f, err := os.CreateTemp(dir, ".client-claims-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(next); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), s.Path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("%w: sync directory: %v", ErrClaimStore, err)
	}
	return nil
}
