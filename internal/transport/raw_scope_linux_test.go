//go:build linux

package transport

import (
	"bytes"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"
)

// Loopback keeps the test frames inside the machine. AF_PACKET on Linux
// supplies an Ethernet-shaped header there as it does on a VLAN or bridge.
func TestScopedRawSocketUsesItsBoundDevice(t *testing.T) {
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	const ether = 0x88b5
	receiver, _, err := ListenRawIface(ether, lo.Index, RawOptions{})
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skip("requires CAP_NET_RAW")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, _, err := ListenRawOpts(ether, RawOptions{IfIndex: lo.Index})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	group := [6]byte{3, 0x57, 0x4d, 0x53, 0x48, 1}
	dst := Addr{MAC: group, Ifindex: int32(lo.Index)}
	payload := []byte("cameshd-bound-transport")
	if err := sender.SendTo(dst, payload); err != nil {
		t.Fatal(err)
	}
	var buf [128]byte
	deadline := time.Now().Add(time.Second)
	for {
		n, addr, _, trunc, errno := receiver.Recv(buf[:])
		if errno == 0 && !trunc && addr.Ifindex == dst.Ifindex && bytes.Equal(buf[:n], payload) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no frame on bound device, recv errno %v", errno)
		}
		time.Sleep(time.Millisecond)
	}
	dst.Ifindex++
	if sender.SendTo(dst, payload) == nil || sender.JoinMulticast(group, int(dst.Ifindex)) == nil {
		t.Fatal("bound socket accepted foreign interface")
	}
}
