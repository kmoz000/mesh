//go:build linux

package uplink

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	ifNameSize = 16
	ifReqSize  = 40
	siocBrAdd  = 0x89a2
	siocBrDel  = 0x89a3
)

// LinuxOps reads the kernel's carrier and bridge membership and changes only
// the two explicitly configured bridge ports.
type LinuxOps struct {
	NativeStationPHY *int   // require live native four-address mode before a mesh handoff when set
	SysRoot          string // empty uses /sys; tests may supply a fixture root
}

func (o LinuxOps) root() string {
	if o.SysRoot != "" {
		return o.SysRoot
	}
	return "/sys"
}

func (o LinuxOps) Carrier(ifname string) (bool, error) {
	if !validName(ifname) {
		return false, errors.New("uplink: invalid interface name")
	}
	data, err := os.ReadFile(filepath.Join(o.root(), "class/net", ifname, "carrier"))
	if errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("uplink: configured wired carrier %s: %w", ifname, err)
	}
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(string(data)) {
	case "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, errors.New("uplink: unexpected carrier value")
	}
}

func (o LinuxOps) Master(ifname string) (string, error) {
	if !validName(ifname) {
		return "", errors.New("uplink: invalid interface name")
	}
	master, err := os.Readlink(filepath.Join(o.root(), "class/net", ifname, "master"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return filepath.Base(master), nil
}

func (LinuxOps) Add(bridge, ifname string) error { return bridgePort(bridge, ifname, true) }
func (LinuxOps) Del(bridge, ifname string) error { return bridgePort(bridge, ifname, false) }

func bridgePort(bridge, ifname string, add bool) error {
	if !validName(bridge) || !validName(ifname) || bridge == ifname {
		return errors.New("uplink: invalid bridge or port")
	}
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return err
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	var req [ifReqSize]byte
	copy(req[:ifNameSize], bridge)
	binary.NativeEndian.PutUint32(req[ifNameSize:ifNameSize+4], uint32(iface.Index))
	cmd := uintptr(siocBrAdd)
	if !add {
		cmd = siocBrDel
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), cmd, uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		if !add && (errno == syscall.EINVAL || errno == syscall.ENODEV) {
			return nil
		}
		return errno
	}
	return nil
}
