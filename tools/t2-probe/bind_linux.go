//go:build linux

package main

import (
	"fmt"
	"net"
	"syscall"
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
