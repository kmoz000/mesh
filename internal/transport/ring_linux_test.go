//go:build linux

package transport

import (
	"syscall"
	"testing"
)

func TestHtons(t *testing.T) {
	if got := htons(0x88B5); got != 0xB588 {
		t.Fatalf("htons(0x88B5)=0x%04X want 0xB588", got)
	}
	if got := htons(0x0800); got != 0x0008 {
		t.Fatalf("htons(0x0800)=0x%04X want 0x0008", got)
	}
	if got := htons(0); got != 0 {
		t.Fatalf("htons(0)=0x%04X want 0", got)
	}
}

func TestRingCloseIdempotentLinux(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("cannot open AF_UNIX socket: %v", err)
	}
	r := &Ring{fd: fd}
	if err := r.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if r.fd != -1 {
		t.Fatalf("fd=%d after Close, want -1", r.fd)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestRingRecvNilLinux(t *testing.T) {
	var r *Ring
	_, _, err := r.Recv(make([]byte, 128))
	if err != ErrRingClosed {
		t.Fatalf("Recv on nil: err=%v want ErrRingClosed", err)
	}
}

func TestRingRecvClosedLinux(t *testing.T) {
	r := &Ring{fd: -1}
	_, _, err := r.Recv(make([]byte, 128))
	if err != ErrRingClosed {
		t.Fatalf("Recv on closed: err=%v want ErrRingClosed", err)
	}
}

func TestRingRecvEmptyBufLinux(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("cannot open AF_UNIX socket: %v", err)
	}
	r := &Ring{fd: fd}
	defer r.Close()
	_, _, err = r.Recv(nil)
	if err != syscall.EINVAL {
		t.Fatalf("Recv(nil): err=%v want EINVAL", err)
	}
}

func BenchmarkHtons(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = htons(0x88B5)
	}
}
