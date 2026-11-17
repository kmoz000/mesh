//go:build linux

package transport

import (
	"fmt"
	"io"
	"syscall"
	"unsafe"
)

// CharDev is a client for the /dev/wmesh character device provided by the
// wmesh_ethertype kernel module. It provides lower-latency frame delivery
// than AF_PACKET by bypassing the socket layer.
type CharDev struct {
	fd   int
	open bool
}

const wmeshDevPath = "/dev/wmesh"

func OpenCharDev() (*CharDev, error) {
	fd, err := syscall.Open(wmeshDevPath, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", wmeshDevPath, err)
	}
	return &CharDev{fd: fd, open: true}, nil
}

// Recv reads one frame from the character device. The caller's buf must be at
// least chardevHeaderLen + max_frame bytes (the kernel returns EMSGSIZE if the
// buffer is too small for the queued frame).
func (c *CharDev) Recv(buf []byte) (int, Addr, error) {
	if c == nil || !c.open {
		return 0, Addr{}, syscall.EBADF
	}
	if len(buf) < chardevHeaderLen {
		return 0, Addr{}, syscall.EINVAL
	}
	r1, _, e := syscall.Syscall(
		syscall.SYS_READ,
		uintptr(c.fd),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if e != 0 {
		return 0, Addr{}, e
	}
	n := int(r1)
	if n < chardevHeaderLen {
		return 0, Addr{}, syscall.EBADMSG
	}
	from, payloadLen, ok := decodeChardevHeader(buf[:chardevHeaderLen])
	if !ok || chardevHeaderLen+payloadLen > n {
		return 0, Addr{}, syscall.EBADMSG
	}
	copy(buf, buf[chardevHeaderLen:chardevHeaderLen+payloadLen])
	return payloadLen, from, nil
}

func (c *CharDev) Send(buf []byte, to Addr) error {
	if c == nil || !c.open {
		return syscall.EBADF
	}
	if to.Ifindex <= 0 {
		return fmt.Errorf("chardev send: invalid ifindex %d", to.Ifindex)
	}
	if len(buf) > 0xFFFF {
		return fmt.Errorf("chardev send: payload too large (%d bytes)", len(buf))
	}
	frame := make([]byte, chardevHeaderLen+len(buf))
	encodeChardevHeader(frame[:chardevHeaderLen], to, len(buf))
	copy(frame[chardevHeaderLen:], buf)
	n, err := syscall.Write(c.fd, frame)
	if err != nil {
		return fmt.Errorf("chardev write: %w", err)
	}
	if n != len(frame) {
		return io.ErrShortWrite
	}
	return nil
}

// Fd returns the device file descriptor for ppoll integration, or -1 when the
// device is nil, closed, or a zero value (whose fd field would otherwise read
// as 0, i.e. stdin).
func (c *CharDev) Fd() int {
	if c == nil || !c.open {
		return -1
	}
	return c.fd
}

func (c *CharDev) Close() error {
	if c == nil || !c.open {
		return nil
	}
	err := syscall.Close(c.fd)
	c.fd = -1
	c.open = false
	return err
}
