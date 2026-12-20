//go:build linux

package uplink

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"

	"wantasticmesh/internal/transport"
)

// Only an explicit down indication on the configured interface can wake
// policy early. Bridge-port notifications and carrier-up updates are noise.
func wiredLossIndex(packet []byte, wired string) int {
	msgs, err := syscall.ParseNetlinkMessage(packet)
	if err != nil {
		return 0
	}
	for i := range msgs {
		msg := &msgs[i]
		if msg.Header.Type != syscall.RTM_NEWLINK || len(msg.Data) < syscall.SizeofIfInfomsg || msg.Data[0] == syscall.AF_BRIDGE {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(msg)
		if err != nil {
			continue
		}
		var matchingName, down bool
		for _, a := range attrs {
			switch a.Attr.Type {
			case syscall.IFLA_IFNAME:
				matchingName = string(bytes.TrimSuffix(a.Value, []byte{0})) == wired
			case 33: // IFLA_CARRIER (u8)
				down = len(a.Value) == 1 && a.Value[0] == 0
			}
		}
		if matchingName && down {
			return int(int32(binary.NativeEndian.Uint32(msg.Data[4:8])))
		}
	}
	return 0
}

// ListenWiredLoss registers kernel carrier loss on the caller’s ppoll loop.
// The same thread owns both callbacks and regular reconciles.
// Losing this auxiliary descriptor leaves the periodic path active.
func ListenWiredLoss(loop *transport.Loop, wired string, onLoss func()) (func(), error) {
	return listenWiredEvents(loop, wired, netip.Addr{}, onLoss)
}

// ListenWiredServiceLoss also wakes when the kernel withdraws this service's
// IPv4 /32 on the wired interface. Link and route messages can arrive in
// either order. The worker separately reads carrier and verifies ownership.
func ListenWiredServiceLoss(loop *transport.Loop, wired string, service netip.Addr, onLoss func()) (func(), error) {
	if !service.Is4() {
		return nil, fmt.Errorf("wired service requires an IPv4 destination")
	}
	return listenWiredEvents(loop, wired, service, onLoss)
}

func withdrawnServiceIndex(packet []byte, service netip.Addr) int {
	msgs, err := syscall.ParseNetlinkMessage(packet)
	if err != nil {
		return 0
	}
	for i := range msgs {
		msg := &msgs[i]
		if msg.Header.Type != syscall.RTM_DELROUTE || len(msg.Data) < syscall.SizeofRtMsg ||
			msg.Data[0] != syscall.AF_INET || msg.Data[1] != 32 || msg.Data[7] != syscall.RTN_UNICAST {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(msg)
		if err != nil {
			continue
		}
		table := uint32(msg.Data[4])
		var index int
		var dst netip.Addr
		for _, a := range attrs {
			switch a.Attr.Type {
			case syscall.RTA_TABLE:
				if len(a.Value) != 4 {
					return 0
				}
				table = binary.NativeEndian.Uint32(a.Value)
			case syscall.RTA_DST:
				dst, _ = netip.AddrFromSlice(a.Value)
			case syscall.RTA_OIF:
				if len(a.Value) == 4 {
					index = int(binary.NativeEndian.Uint32(a.Value))
				}
			}
		}
		if dst == service && table == syscall.RT_TABLE_MAIN && index > 0 {
			return index
		}
	}
	return 0
}

func listenWiredEvents(loop *transport.Loop, wired string, service netip.Addr, onLoss func()) (func(), error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	groups := uint32(1) // RTMGRP_LINK
	if service.Is4() {
		groups |= 0x40
	} // RTMGRP_IPV4_ROUTE
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: groups}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	closeFD := func() {
		if fd >= 0 {
			loop.Remove(fd)
			syscall.Close(fd)
			fd = -1
		}
	}
	retire := func() {
		closeFD()
		fmt.Fprintln(os.Stderr, "agent uplink carrier listener stopped; continuing with polling")
	}
	var buf [32768]byte
	loop.AddWithFault(fd, func() {
		n, _, flags, from, err := syscall.Recvmsg(fd, buf[:], nil, syscall.MSG_DONTWAIT)
		if err == syscall.EAGAIN || err == syscall.EINTR || err == syscall.ENOBUFS {
			return
		}
		if err != nil {
			retire()
			return
		}
		sender, ok := from.(*syscall.SockaddrNetlink)
		if !ok || sender.Pid != 0 || flags&syscall.MSG_TRUNC != 0 {
			return
		}
		index := wiredLossIndex(buf[:n], wired)
		if index == 0 && service.Is4() {
			index = withdrawnServiceIndex(buf[:n], service)
		}
		if index > 0 {
			if current, err := net.InterfaceByName(wired); err == nil && current.Index == index {
				onLoss()
			}
		}
	}, func() {
		// A multicast receive overrun is recoverable. The scheduled carrier
		// check covers lost notifications, and newer messages remain useful.
		reason, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_ERROR)
		if err == nil && reason == int(syscall.ENOBUFS) {
			return
		}
		retire()
	})
	return closeFD, nil
}
