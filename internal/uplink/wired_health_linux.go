//go:build linux

package uplink

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const wiredARPTimeout = 80 * time.Millisecond

// WiredReachable uses an ARP request on the wired port's ifindex, so an
// alternate mesh route cannot make a broken wired path appear healthy. Its
// sender protocol address is zero: the probe does not claim the bridge IP or
// alter the upstream neighbor mapping when wired is detached.
func (LinuxOps) WiredReachable(bridge, wired, target string) (bool, error) {
	if !validName(bridge) || !validName(wired) || bridge == wired {
		return false, errors.New("uplink: invalid wired health interfaces")
	}
	br, err := net.InterfaceByName(bridge)
	if err != nil {
		return false, err
	}
	port, err := net.InterfaceByName(wired)
	if err != nil {
		return false, err
	}
	if port.Flags&net.FlagUp == 0 || len(port.HardwareAddr) != 6 {
		return false, errors.New("uplink: wired port is not up with an Ethernet address")
	}
	if target == "auto" {
		target, err = bridgeDefaultGateway(bridge, "/proc/net/route")
		if err != nil {
			return false, err
		}
	}
	parsed := net.ParseIP(target)
	if parsed == nil {
		return false, errors.New("uplink: wired health target must be a unicast IPv4 address")
	}
	ip := parsed.To4()
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
		return false, errors.New("uplink: wired health target must be a unicast IPv4 address")
	}
	addrs, err := br.Addrs()
	if err != nil {
		return false, err
	}
	onLink := false
	for _, addr := range addrs {
		if subnet, ok := addr.(*net.IPNet); ok && subnet.IP.To4() != nil && subnet.Contains(ip) && !subnet.IP.Equal(ip) {
			onLink = true
			break
		}
	}
	if !onLink {
		return false, fmt.Errorf("uplink: wired health target %s is not on bridge %s LAN", ip, bridge)
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(htons(arpEtherType)))
	if err != nil {
		return false, fmt.Errorf("uplink: wired health ARP socket: %w", err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(arpEtherType), Ifindex: port.Index}); err != nil {
		return false, fmt.Errorf("uplink: bind wired health ARP: %w", err)
	}
	tv := syscall.NsecToTimeval(wiredARPTimeout.Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		return false, err
	}
	var target4 [4]byte
	copy(target4[:], ip)
	frame := buildARPProbe(port.HardwareAddr, target4)
	if err := syscall.Sendto(fd, frame[:], 0, &syscall.SockaddrLinklayer{
		Protocol: htons(arpEtherType), Ifindex: port.Index, Halen: 6,
		Addr: [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
	}); err != nil {
		return false, fmt.Errorf("uplink: send wired health ARP: %w", err)
	}
	var recv [256]byte
	deadline := time.Now().Add(wiredARPTimeout)
	for time.Now().Before(deadline) {
		n, from, recvErr := syscall.Recvfrom(fd, recv[:], 0)
		if recvErr == syscall.EAGAIN || recvErr == syscall.EWOULDBLOCK {
			return false, nil
		}
		if recvErr != nil {
			return false, fmt.Errorf("uplink: receive wired health ARP: %w", recvErr)
		}
		if ll, ok := from.(*syscall.SockaddrLinklayer); !ok || ll.Ifindex != port.Index {
			continue
		}
		if arpHealthReply(recv[:n], port.HardwareAddr, target4) {
			return true, nil
		}
	}
	return false, nil
}

func arpHealthReply(frame []byte, portMAC net.HardwareAddr, target [4]byte) bool {
	return len(frame) >= arpFrameSize &&
		binary.BigEndian.Uint16(frame[12:14]) == arpEtherType &&
		binary.BigEndian.Uint16(frame[14:16]) == 1 &&
		binary.BigEndian.Uint16(frame[16:18]) == 0x0800 &&
		frame[18] == 6 && frame[19] == 4 &&
		binary.BigEndian.Uint16(frame[20:22]) == 2 &&
		bytes.Equal(frame[0:6], portMAC) &&
		bytes.Equal(frame[28:32], target[:]) &&
		bytes.Equal(frame[32:38], portMAC) &&
		bytes.Equal(frame[6:12], frame[22:28]) &&
		!bytes.Equal(frame[6:12], portMAC)
}

func bridgeDefaultGateway(bridge, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 4 || fields[0] != bridge || fields[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(fields[3], 16, 32)
		if err != nil || flags&0x3 != 0x3 {
			continue
		} // UP and GATEWAY
		gateway, err := strconv.ParseUint(fields[2], 16, 32)
		if err != nil || gateway == 0 {
			continue
		}
		return net.IPv4(byte(gateway), byte(gateway>>8), byte(gateway>>16), byte(gateway>>24)).String(), nil
	}
	if err := s.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("uplink: no IPv4 default gateway on bridge %s; configure uplink_health_target", bridge)
}
