//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// installCommissionedBindings publishes a previously validated canonical
// mapping. Concurrent enrollment can agree on identical bytes; an existing
// mapping is never replaced.
func installCommissionedBindings(path string, mapping []byte) (err error) {
	if os.Geteuid() != 0 || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return errors.New("commissioning requires root and an absolute canonical mapping path")
	}
	const dirFlags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open("/", dirFlags, 0)
	if err != nil {
		return err
	}
	for _, part := range strings.FieldsFunc(filepath.Dir(path), func(c rune) bool { return c == '/' }) {
		next, openErr := syscall.Openat(fd, part, dirFlags, 0)
		syscall.Close(fd)
		if openErr != nil {
			return openErr
		}
		fd = next
	}
	dir := os.NewFile(uintptr(fd), filepath.Dir(path))
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if info.Mode() != os.ModeDir|0700 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("mapping directory must be root-owned and mode 0700")
	}
	// Use the pinned directory for every pathname operation, even if an
	// ancestor is renamed between creating the temporary file and link(2).
	pinned := "/proc/self/fd/" + strconv.Itoa(fd)
	dest := filepath.Join(pinned, filepath.Base(path))
	if err := matchCommissionedBindings(dest, mapping); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return dir.Sync()
	}
	tmp, err := os.CreateTemp(pinned, ".commission-bindings-*")
	if err != nil {
		return err
	}
	defer func() {
		// Persist both the published name and removal of our staging name.
		err = errors.Join(err, os.Remove(tmp.Name()), dir.Sync())
	}()
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(mapping)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), dest); errors.Is(err, os.ErrExist) {
		return matchCommissionedBindings(dest, mapping)
	} else {
		return err
	}
}

func matchCommissionedBindings(path string, mapping []byte) error {
	before, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if before.Mode() != 0600 || before.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("existing mapping must be a regular root-owned mode-0600 file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, info) || info.Mode() != 0600 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("existing mapping changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(mapping))+1))
	if err != nil {
		return err
	}
	if !bytes.Equal(data, mapping) {
		return fmt.Errorf("existing %s contains a different mapping", filepath.Base(path))
	}
	return f.Sync()
}
