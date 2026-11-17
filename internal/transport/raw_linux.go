//go:build linux

package transport

import (
	"fmt"
	"syscall"
	"unsafe"
)

// Raw is a non-blocking AF_PACKET SOCK_DGRAM socket bound to EtherType. With
// SOCK_DGRAM the kernel builds the Ethernet header on send and strips it on
// receive; the daemon sees only the payload and the source/dest in sockaddr_ll.
type Raw struct {
	fd       int
	protocol uint16 // network byte order
}

// ListenRaw opens a packet socket for the given EtherType on all interfaces.
// Use JoinMulticast to receive multicast frames.
func ListenRaw(ethertype uint16) (*Raw, error) {
	proto := htons(ethertype)
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM, int(proto))
	if err != nil {
		return nil, fmt.Errorf("open AF_PACKET socket: %w", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: proto}); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("bind packet socket: %w", err)
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("set nonblocking: %w", err)
	}
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 256*1024); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("set receive buffer: %w", err)
	}
	return &Raw{fd: fd, protocol: proto}, nil
}

// Fd returns the underlying file descriptor for the event loop.
func (r *Raw) Fd() int { return r.fd }

// Close closes the socket.
func (r *Raw) Close() error { return syscall.Close(r.fd) }

// JoinMulticast joins the multicast group on the given interface index.
func (r *Raw) JoinMulticast(group [6]byte, ifindex int) error {
	// struct packet_mreq: ifindex(4) type(2) alen(2) address(8) = 16 bytes
	var req [16]byte
	req[0] = byte(ifindex)
	req[1] = byte(ifindex >> 8)
	req[2] = byte(ifindex >> 16)
	req[3] = byte(ifindex >> 24)
	req[4] = byte(syscall.PACKET_MR_MULTICAST)
	req[5] = 0
	req[6] = 6 // alen
	req[7] = 0
	copy(req[8:14], group[:])
	if err := syscall.SetsockoptString(r.fd, syscall.SOL_PACKET, syscall.PACKET_ADD_MEMBERSHIP, string(req[:])); err != nil {
		return fmt.Errorf("join multicast on ifindex %d: %w", ifindex, err)
	}
	return nil
}

// Recv reads one frame payload (no Ethernet header) into buf. It returns the
// payload length, the source address (MAC + ifindex), whether the payload was
// truncated, and a raw errno (0 on success, EAGAIN when empty).
func (r *Raw) Recv(buf []byte) (n int, from Addr, truncated bool, errno syscall.Errno) {
	if len(buf) == 0 {
		return 0, Addr{}, false, syscall.EINVAL
	}
	var sa [sockaddrLLLen]byte
	salen := uint32(len(sa))
	r1, _, e := syscall.Syscall6(
		syscall.SYS_RECVFROM,
		uintptr(r.fd),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(syscall.MSG_TRUNC),
		uintptr(unsafe.Pointer(&sa[0])),
		uintptr(unsafe.Pointer(&salen)),
	)
	if e != 0 {
		return 0, Addr{}, false, e
	}
	from, _ = parseLL(sa[:])
	size := int(r1)
	if size > len(buf) {
		return len(buf), from, true, 0
	}
	return size, from, false, 0
}

// SendTo sends b to dst. The kernel builds the Ethernet header from the
// sockaddr_ll fields (dest MAC, ifindex, protocol).
func (r *Raw) SendTo(dst Addr, b []byte) error {
	sa := &syscall.SockaddrLinklayer{
		Protocol: r.protocol,
		Ifindex:  int(dst.Ifindex),
		Halen:    6,
	}
	copy(sa.Addr[:6], dst.MAC[:])
	if err := syscall.Sendto(r.fd, b, 0, sa); err != nil {
		return fmt.Errorf("sendto: %w", err)
	}
	return nil
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }
