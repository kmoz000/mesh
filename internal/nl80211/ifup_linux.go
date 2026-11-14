//go:build linux

package nl80211

import (
	"fmt"
	"strings"
	"syscall"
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
