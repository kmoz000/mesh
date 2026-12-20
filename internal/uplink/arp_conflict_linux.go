//go:build linux

package uplink

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"wantasticmesh/internal/nl80211"
)

const (
	arpEtherType     = 0x0806
	arpFrameSize     = 42
	arpProbeTimeout  = 100 * time.Millisecond
	arpProbeAttempts = 3
	arpMaxLocalIPv4  = 4
)

func htons(v uint16) uint16 {
	var wire [2]byte
	binary.BigEndian.PutUint16(wire[:], v)
	return binary.NativeEndian.Uint16(wire[:])
}

// OwnAddressConflict sends bounded ARP duplicate-address probes on the
// associated but still unbridged mesh station. A response for one of the
// bridge's own IPv4 addresses means joining that bridge would duplicate an
// upstream address. Silence is not proof of end-to-end forwarding; the
// operator still must qualify client traffic after the handoff.
func (ops LinuxOps) OwnAddressConflict(bridge, mesh string) (bool, error) {
	if !validName(bridge) || !validName(mesh) || bridge == mesh {
		return false, errors.New("uplink: invalid address probe interfaces")
	}
	br, err := net.InterfaceByName(bridge)
	if err != nil {
		return false, err
	}
	sta, err := net.InterfaceByName(mesh)
	if err != nil {
		return false, err
	}
	if sta.Flags&net.FlagUp == 0 || len(sta.HardwareAddr) != 6 {
		return false, errors.New("uplink: mesh station is not up with an Ethernet address")
	}
	// A driver restart can replace the station while keeping its name. Check
	// the kernel ifindex used for the ARP bind as well as PHY and mode.
	if ops.NativeStationPHY != nil {
		if err := VerifyNativeStation(sta, *ops.NativeStationPHY); err != nil {
			return false, err
		}
	}
	addrs, err := br.Addrs()
	if err != nil {
		return false, err
	}
	var own [arpMaxLocalIPv4][4]byte
	nOwn := 0
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP.To4()
		if ip == nil || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			continue
		}
		if nOwn == len(own) {
			return false, errors.New("uplink: too many bridge IPv4 addresses for bounded preflight")
		}
		copy(own[nOwn][:], ip)
		nOwn++
	}
	if nOwn == 0 {
		return false, nil
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(htons(arpEtherType)))
	if err != nil {
		return false, fmt.Errorf("uplink: ARP probe socket: %w", err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(arpEtherType), Ifindex: sta.Index}); err != nil {
		return false, fmt.Errorf("uplink: bind ARP probe: %w", err)
	}
	// Send a probe for every address in each round. Replies may be delayed
	// or reordered, so match every reply against the complete address set.
	var recv [256]byte
	dest := &syscall.SockaddrLinklayer{
		Protocol: htons(arpEtherType), Ifindex: sta.Index, Halen: 6,
		Addr: [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
	}
	for attempt := 0; attempt < arpProbeAttempts; attempt++ {
		for _, target := range own[:nOwn] {
			frame := buildARPProbe(sta.HardwareAddr, target)
			if err := syscall.Sendto(fd, frame[:], 0, dest); err != nil {
				return false, fmt.Errorf("uplink: send ARP probe: %w", err)
			}
		}
		deadline := time.Now().Add(arpProbeTimeout)
		for remaining := time.Until(deadline); remaining > 0; remaining = time.Until(deadline) {
			timeout := syscall.NsecToTimeval(remaining.Nanoseconds())
			if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
				return false, fmt.Errorf("uplink: ARP probe timeout: %w", err)
			}
			n, _, err := syscall.Recvfrom(fd, recv[:], 0)
			if err == syscall.EINTR {
				continue
			}
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
				break
			}
			if err != nil {
				return false, fmt.Errorf("uplink: receive ARP probe: %w", err)
			}
			for _, target := range own[:nOwn] {
				if arpReplyConflicts(recv[:n], sta.HardwareAddr, target) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func buildARPProbe(src net.HardwareAddr, target [4]byte) [arpFrameSize]byte {
	var frame [arpFrameSize]byte
	for i := 0; i < 6; i++ {
		frame[i] = 0xff
	}
	copy(frame[6:12], src)
	binary.BigEndian.PutUint16(frame[12:14], arpEtherType)
	binary.BigEndian.PutUint16(frame[14:16], 1)      // Ethernet
	binary.BigEndian.PutUint16(frame[16:18], 0x0800) // IPv4
	frame[18], frame[19] = 6, 4
	binary.BigEndian.PutUint16(frame[20:22], 1) // request
	copy(frame[22:28], src)
	copy(frame[38:42], target[:]) // zero sender IP is an address-conflict probe
	return frame
}

func arpReplyConflicts(frame []byte, ownMAC net.HardwareAddr, target [4]byte) bool {
	if len(frame) < arpFrameSize || binary.BigEndian.Uint16(frame[12:14]) != arpEtherType ||
		binary.BigEndian.Uint16(frame[14:16]) != 1 || binary.BigEndian.Uint16(frame[16:18]) != 0x0800 ||
		frame[18] != 6 || frame[19] != 4 || binary.BigEndian.Uint16(frame[20:22]) != 2 {
		return false
	}
	if !bytes.Equal(frame[28:32], target[:]) || bytes.Equal(frame[22:28], ownMAC) ||
		!bytes.Equal(frame[22:28], frame[6:12]) {
		return false
	}
	return true
}

// VerifyNativeStation reads the live four-address setting before a handoff.
func VerifyNativeStation(sta *net.Interface, phy int) error {
	interfaces, err := nl80211.Interfaces()
	if err != nil {
		return fmt.Errorf("read native station mode: %w", err)
	}
	for _, iface := range interfaces {
		if iface.Name == sta.Name && iface.Ifindex == sta.Index && iface.Wiphy == phy &&
			iface.Type == nl80211.InterfaceTypeStation && iface.FourAddr {
			return nil
		}
	}
	return fmt.Errorf("station %s on phy%d lacks live four-address confirmation", sta.Name, phy)
}
