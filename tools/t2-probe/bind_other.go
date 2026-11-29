//go:build !linux

package main

import (
	"errors"
	"net"
)

func bindProbeInterface(_ net.PacketConn, _ string) error {
	return errors.New("interface binding requires Linux")
}
