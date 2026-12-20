//go:build !linux

package main

import (
	"errors"
	"net"
)

func bindProbeInterface(_ net.PacketConn, _ string) error {
	return errors.New("interface binding requires Linux")
}

func verifyProbePath(_, _, _ string) error {
	return errors.New("adaptation probe route verification requires Linux")
}
