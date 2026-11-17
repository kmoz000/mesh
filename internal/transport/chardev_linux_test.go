//go:build linux

package transport

import (
	"syscall"
	"testing"
)

// pipeDev returns a CharDev reading from one end of a pipe and the write end,
// so Recv's header parsing and payload compaction can be exercised without
// the kernel module.
func pipeDev(t *testing.T) (*CharDev, int) {
	t.Helper()
	var p [2]int
	if err := syscall.Pipe(p[:]); err != nil {
		t.Skipf("pipe: %v", err)
	}
	dev := &CharDev{fd: p[0], open: true}
	t.Cleanup(func() {
		dev.Close()
		syscall.Close(p[1])
	})
	return dev, p[1]
}

func TestCharDevRecvFromPipe(t *testing.T) {
	dev, w := pipeDev(t)
	from := Addr{Ifindex: 9, MAC: [6]byte{0x02, 0xaa, 0xbb, 0xcc, 0xdd, 0xee}}
	payload := []byte("hello, mesh")

	frame := make([]byte, chardevHeaderLen+len(payload))
	encodeChardevHeader(frame, from, len(payload))
	copy(frame[chardevHeaderLen:], payload)
	if _, err := syscall.Write(w, frame); err != nil {
		t.Fatal(err)
	}

	buf := make([]byte, 128)
	n, got, err := dev.Recv(buf)
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if n != len(payload) {
		t.Fatalf("n=%d want %d", n, len(payload))
	}
	if string(buf[:n]) != string(payload) {
		t.Fatalf("payload=%q want %q (must be compacted to the front of buf)", buf[:n], payload)
	}
	if got != from {
		t.Fatalf("from=%+v want %+v", got, from)
	}
}

func TestCharDevRecvShortFrame(t *testing.T) {
	dev, w := pipeDev(t)
	// Header claims 10 payload bytes but only 4 follow.
	frame := make([]byte, chardevHeaderLen+4)
	encodeChardevHeader(frame, Addr{Ifindex: 1}, 10)
	if _, err := syscall.Write(w, frame); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dev.Recv(make([]byte, 128)); err != syscall.EBADMSG {
		t.Fatalf("Recv short frame: err=%v want EBADMSG", err)
	}
}

func TestCharDevRecvHeaderOnlyShortRead(t *testing.T) {
	dev, w := pipeDev(t)
	if _, err := syscall.Write(w, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dev.Recv(make([]byte, 128)); err != syscall.EBADMSG {
		t.Fatalf("Recv 3-byte read: err=%v want EBADMSG", err)
	}
}

func TestCharDevRecvNonblockEmpty(t *testing.T) {
	dev, _ := pipeDev(t)
	if err := syscall.SetNonblock(dev.fd, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dev.Recv(make([]byte, 128)); err != syscall.EAGAIN {
		t.Fatalf("Recv on empty nonblocking fd: err=%v want EAGAIN", err)
	}
}

func TestCharDevRecvBufTooSmall(t *testing.T) {
	dev, _ := pipeDev(t)
	if _, _, err := dev.Recv(make([]byte, chardevHeaderLen-1)); err != syscall.EINVAL {
		t.Fatalf("Recv with tiny buf: err=%v want EINVAL", err)
	}
}

func TestCharDevSendToPipe(t *testing.T) {
	var p [2]int
	if err := syscall.Pipe(p[:]); err != nil {
		t.Skipf("pipe: %v", err)
	}
	defer syscall.Close(p[0])
	dev := &CharDev{fd: p[1], open: true}
	defer dev.Close()

	to := Addr{Ifindex: 4, MAC: [6]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66}}
	payload := []byte{0xde, 0xad, 0xbe, 0xef}
	if err := dev.Send(payload, to); err != nil {
		t.Fatalf("Send: %v", err)
	}
	buf := make([]byte, 64)
	n, err := syscall.Read(p[0], buf)
	if err != nil {
		t.Fatal(err)
	}
	if n != chardevHeaderLen+len(payload) {
		t.Fatalf("wrote %d bytes want %d", n, chardevHeaderLen+len(payload))
	}
	got, plen, ok := decodeChardevHeader(buf[:n])
	if !ok || got != to || plen != len(payload) {
		t.Fatalf("header: ok=%v addr=%+v plen=%d", ok, got, plen)
	}
	if string(buf[chardevHeaderLen:n]) != string(payload) {
		t.Fatalf("payload=%x want %x", buf[chardevHeaderLen:n], payload)
	}
}

func TestCharDevSendRejectsBadArgs(t *testing.T) {
	dev, _ := pipeDev(t)
	if err := dev.Send([]byte{1}, Addr{Ifindex: 0}); err == nil {
		t.Fatal("Send with ifindex 0 should fail")
	}
	if err := dev.Send(make([]byte, 0x10000), Addr{Ifindex: 1}); err == nil {
		t.Fatal("Send with 65536-byte payload should fail")
	}
	var closed *CharDev
	if err := closed.Send([]byte{1}, Addr{Ifindex: 1}); err != syscall.EBADF {
		t.Fatalf("Send on nil: err=%v want EBADF", err)
	}
}

func TestCharDevFdClosedOrZero(t *testing.T) {
	var zero CharDev
	if zero.Fd() != -1 {
		t.Fatalf("zero-value Fd()=%d want -1", zero.Fd())
	}
	dev, _ := pipeDev(t)
	if dev.Fd() < 0 {
		t.Fatalf("open Fd()=%d want >= 0", dev.Fd())
	}
	dev.Close()
	if dev.Fd() != -1 {
		t.Fatalf("closed Fd()=%d want -1", dev.Fd())
	}
	if _, _, err := dev.Recv(make([]byte, 64)); err != syscall.EBADF {
		t.Fatalf("Recv after Close: err=%v want EBADF", err)
	}
}
