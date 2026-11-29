//go:build linux

package main

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func bindProbeInterface(conn net.PacketConn, name string) error {
	socket, ok := conn.(syscall.Conn)
	if !ok {
		return fmt.Errorf("raw socket does not expose a file descriptor")
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return err
	}
	var bindErr error
	if err := raw.Control(func(fd uintptr) {
		bindErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, name)
	}); err != nil {
		return err
	}
	return bindErr
}

func verifyProbePath(ifname, source, target string) error {
	if ifname == "" || net.ParseIP(source).To4() == nil || net.ParseIP(target).To4() == nil || source == target {
		return fmt.Errorf("adaptation probe requires exact IPv4 source, target and interface")
	}
	device, err := net.InterfaceByName(ifname)
	if err != nil {
		return err
	}
	addrs, err := device.Addrs()
	if err != nil {
		return err
	}
	found := false
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		if err == nil && ip.String() == source {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("source %s is not assigned to %s", source, ifname)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ip", "-4", "route", "get", target, "from", source).Output()
	if err != nil {
		return fmt.Errorf("route readback: %w", err)
	}
	fields := strings.Fields(string(out))
	if routeValue(fields, "dev") != ifname || routeValue(fields, "src") != source {
		return fmt.Errorf("route does not retain exact source and interface")
	}
	return nil
}

func routeValue(fields []string, key string) string {
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == key {
			return fields[i+1]
		}
	}
	return ""
}
