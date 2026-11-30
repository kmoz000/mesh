//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

type fileID struct {
	SHA  string
	Mode os.FileMode
}

func trustedOpen(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		f.Close()
		return nil, fmt.Errorf("untrusted regular file: %s", path)
	}
	return f, nil
}

func identify(path string) (fileID, error) {
	f, err := trustedOpen(path)
	if err != nil {
		return fileID{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fileID{}, err
	}
	st, err := f.Stat()
	if err != nil {
		return fileID{}, err
	}
	return fileID{hex.EncodeToString(h.Sum(nil)), st.Mode().Perm()}, nil
}

// A known old file may be atomically replaced. A path expected to be absent
// uses link(2) so a concurrent arrival cannot be overwritten. All participating
// configuration writers must be excluded for replacement of an existing file.
func publish(src, dst string, wanted fileID, old *fileID) error {
	input, err := trustedOpen(src)
	if err != nil {
		return err
	}
	defer input.Close()
	d := filepath.Dir(dst)
	temp, err := os.CreateTemp(d, ".camesh-parent-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	h := sha256.New()
	if _, err = io.Copy(io.MultiWriter(temp, h), input); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != wanted.SHA {
		return errors.New("staged file hash mismatch")
	}
	if err = temp.Chmod(wanted.Mode); err != nil {
		return err
	}
	if err = temp.Sync(); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if old == nil {
		err = os.Link(temp.Name(), dst)
	} else {
		got, e := identify(dst)
		if e != nil || got != *old {
			return errors.New("destination no longer matches recorded original")
		}
		err = os.Rename(temp.Name(), dst)
	}
	if err != nil {
		return err
	}
	return syncDir(d)
}

func check(path string, want fileID) error {
	have, err := identify(path)
	if err != nil || have != want {
		return fmt.Errorf("unexpected file identity: %s", path)
	}
	return nil
}

func writeOnce(path string, b []byte, mode os.FileMode) error {
	// Entry visibility is atomic, as this is used for commit decisions.
	d := filepath.Dir(path)
	f, err := os.CreateTemp(d, ".receipt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); err != nil {
		return err
	}
	return syncDir(d)
}
