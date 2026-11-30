//go:build linux

package routefailover

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
)

// Announce only the dedicated address after verifying its new route owner.
// The old station MAC can otherwise stay in the gateway's neighbor cache.
func (m *Manager) announceAddress(iface string) error {
	if err := m.owned(iface); err != nil {
		return err
	}
	if ops, ok := m.ops.(interface{ AnnounceAddress(string, string) error }); ok {
		return ops.AnnounceAddress(iface, m.cfg.Address)
	}
	return nil
}

func (LinuxOps) AnnounceAddress(iface, cidr string) error {
	dev, err := net.InterfaceByName(iface)
	if err != nil {
		return err
	}
	if len(dev.HardwareAddr) != 6 || dev.Flags&net.FlagUp == 0 {
		return errors.New("address announcement needs an active Ethernet-compatible station")
	}
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsGlobalUnicast() {
		return errors.New("address announcement needs a local unicast IPv4 address")
	}
	addrs, err := dev.Addrs()
	if err != nil {
		return err
	}
	for _, addr := range addrs {
		if addr.String() == cidr {
			// A packet datagram socket lets the kernel supply the Ethernet
			// header for this station and destination.
			protocol := binary.NativeEndian.Uint16([]byte{0x08, 0x06})
			fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, int(protocol))
			if err != nil {
				return err
			}
			defer syscall.Close(fd)
			to := syscall.SockaddrLinklayer{Protocol: protocol, Ifindex: dev.Index, Halen: 6,
				Addr: [8]byte{255, 255, 255, 255, 255, 255}}
			// IPv4 ARP announcement. Sender and target protocol addresses
			// both identify our newly moved address (RFC 5227 section 2.3).
			arp := [28]byte{0, 1, 8, 0, 6, 4, 0, 1}
			copy(arp[8:14], dev.HardwareAddr)
			ip := prefix.Addr().As4()
			copy(arp[14:18], ip[:])
			copy(arp[24:], ip[:])
			return syscall.Sendto(fd, arp[:], 0, &to)
		}
	}
	return fmt.Errorf("interface %s no longer owns %s", iface, cidr)
}
