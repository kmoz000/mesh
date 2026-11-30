//go:build linux

package nl80211

import (
	"encoding/binary"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// SetInterfaceUp sets IFF_UP without invoking an external command. It mirrors
// the small SIOCSIFFLAGS operation used by ip link set dev <name> up.
func SetInterfaceUp(name string) error {
	if name == "" || len(name) >= 16 || strings.IndexByte(name, 0) >= 0 {
		return ErrInvalid
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	var ifr [40]byte // struct ifreq on the supported Linux ABIs
	copy(ifr[:16], name)
	const (
		siocgifflags = 0x8913
		siocsifflags = 0x8914
		iffUp        = 0x1
	)
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), siocgifflags, uintptr(unsafe.Pointer(&ifr[0])))
	if errno != 0 {
		return fmt.Errorf("nl80211: get interface flags %s: %w", name, errno)
	}
	flags := *(*uint16)(unsafe.Pointer(&ifr[16])) | iffUp
	*(*uint16)(unsafe.Pointer(&ifr[16])) = flags
	_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), siocsifflags, uintptr(unsafe.Pointer(&ifr[0])))
	if errno != 0 {
		return fmt.Errorf("nl80211: set interface up %s: %w", name, errno)
	}
	return nil
}

// SetCreatedStationUp addresses the new persistent WDS vdev by ifindex.
// RTM_NEWLINK changes only IFF_UP; a later device reusing its name is never
// the target. The regular name-based operation remains available to callers.
func SetCreatedStationUp(receipt Interface) error {
	if err := withClient(func(c *Client) error { _, err := c.createdStation(receipt, true); return err }); err != nil {
		return err
	}
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	timeout := syscall.NsecToTimeval((2 * time.Second).Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
		return err
	}
	var msg [syscall.NLMSG_HDRLEN + syscall.SizeofIfInfomsg]byte
	order := binary.NativeEndian
	order.PutUint32(msg[:4], uint32(len(msg)))
	order.PutUint16(msg[4:6], syscall.RTM_NEWLINK)
	order.PutUint16(msg[6:8], syscall.NLM_F_REQUEST|syscall.NLM_F_ACK)
	order.PutUint32(msg[8:12], 1)
	info := msg[syscall.NLMSG_HDRLEN:]
	order.PutUint32(info[4:8], uint32(receipt.Ifindex))
	order.PutUint32(info[8:12], syscall.IFF_UP)
	order.PutUint32(info[12:16], syscall.IFF_UP)
	if err := syscall.Sendto(fd, msg[:], 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return err
	}
	var reply [4096]byte
	n, src, err := syscall.Recvfrom(fd, reply[:], 0)
	if err != nil {
		return err
	}
	kernel, ok := src.(*syscall.SockaddrNetlink)
	if !ok || kernel.Pid != 0 {
		return ErrMalformed
	}
	replies, err := syscall.ParseNetlinkMessage(reply[:n])
	if err != nil {
		return err
	}
	if len(replies) != 1 || replies[0].Header.Seq != 1 || replies[0].Header.Type != syscall.NLMSG_ERROR || len(replies[0].Data) < 4 {
		return ErrMalformed
	}
	code := int32(order.Uint32(replies[0].Data[:4]))
	if code < 0 {
		return syscall.Errno(-code)
	}
	if code != 0 {
		return ErrMalformed
	}
	return nil
}
