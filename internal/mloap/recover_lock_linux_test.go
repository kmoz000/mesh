//go:build linux

package mloap

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRecoveryLockSharedAcrossGuardDirectories(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("owner receipt requires root")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(dir, "owner.json")
	first, err := tryRecoveryLock(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if second, err := tryRecoveryLock(spec); err == nil {
		second.Close()
		t.Fatal("second supervisor acquired the same owner")
	}
	if err := syscall.Flock(int(first.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := tryRecoveryLock(spec)
	if err != nil {
		t.Fatal(err)
	}
	_ = syscall.Flock(int(third.Fd()), syscall.LOCK_UN)
	_ = third.Close()
}
