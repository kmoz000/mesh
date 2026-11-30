//go:build linux

package transport

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Loopback keeps the test frames inside the machine. AF_PACKET on Linux
// supplies an Ethernet-shaped header there as it does on a VLAN or bridge.
func TestScopedRawSocketUsesItsBoundDevice(t *testing.T) {
	b, err := os.ReadFile("/sys/class/net/lo/ifindex")
	if err != nil {
		t.Fatal(err)
	}
	index, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	const ether = 0x88b5
	receiver, _, err := ListenRawIface(ether, index, RawOptions{})
	if (errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)) && os.Getenv("CAMESHD_REQUIRE_PACKET_SOCKET") != "1" {
		t.Skip("requires CAP_NET_RAW")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, _, err := ListenRawOpts(ether, RawOptions{IfIndex: index})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	group := [6]byte{3, 0x57, 0x4d, 0x53, 0x48, 1}
	dst := Addr{MAC: group, Ifindex: int32(index)}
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
