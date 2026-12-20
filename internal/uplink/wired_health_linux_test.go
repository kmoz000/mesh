//go:build linux

package uplink

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestBridgeDefaultGatewayUsesNamedBridge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "route")
	data := "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n" +
		"eth0 00000000 0101010A 0003 0 0 0 00000000 0 0 0\n" +
		"br-lan 00000000 FFFFFFFF 0003 0 0 10 FFFFFFFF 0 0 0\n" +
		fmt.Sprintf("br-lan 00000000 %08X 0003 0 0 10 00000000 0 0 0\n", binary.NativeEndian.Uint32([]byte{192, 168, 2, 1}))
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := bridgeDefaultGateway("br-lan", path)
	if err != nil || got != "192.168.2.1" {
		t.Fatalf("bridge gateway = %q, %v", got, err)
	}
	if _, err := bridgeDefaultGateway("wmbhsta0", path); err == nil {
		t.Fatal("accepted missing default gateway")
	}
}

func TestARPHealthReplyRequiresExactPortAndTarget(t *testing.T) {
	mac := net.HardwareAddr{2, 3, 4, 5, 6, 7}
	peer := net.HardwareAddr{8, 9, 10, 11, 12, 13}
	target := [4]byte{192, 168, 2, 1}
	frame := buildARPProbe(mac, target)
	copy(frame[0:6], mac)
	copy(frame[6:12], peer)
	binary.BigEndian.PutUint16(frame[20:22], 2)
	copy(frame[22:28], peer)
	copy(frame[28:32], target[:])
	copy(frame[32:38], mac)
	copy(frame[38:42], []byte{0, 0, 0, 0}) // reply targets the probe's unspecified sender IP
	if !arpHealthReply(frame[:], mac, target) {
		t.Fatal("valid targeted reply rejected")
	}
	frame[0]++
	if arpHealthReply(frame[:], mac, target) {
		t.Fatal("accepted reply to another port")
	}
	frame[0]--
	frame[28]++
	if arpHealthReply(frame[:], mac, target) {
		t.Fatal("accepted reply from another target")
	}
	frame[28]--
	frame[38] = 10
	if arpHealthReply(frame[:], mac, target) {
		t.Fatal("accepted reply to nonzero protocol address")
	}
}

func TestWiredIngressRejectsOutgoingAndOtherPorts(t *testing.T) {
	if !wiredIngressReply(&syscall.SockaddrLinklayer{Ifindex: 3, Pkttype: syscall.PACKET_HOST}, 3) {
		t.Fatal("directed wired reply rejected")
	}
	for _, from := range []*syscall.SockaddrLinklayer{
		{Ifindex: 3, Pkttype: syscall.PACKET_OUTGOING},
		{Ifindex: 3, Pkttype: syscall.PACKET_BROADCAST},
		{Ifindex: 4, Pkttype: syscall.PACKET_HOST},
	} {
		if wiredIngressReply(from, 3) {
			t.Fatalf("accepted non-wired ingress %+v", from)
		}
	}
}

func TestPacketSocketARPProtocolByteOrder(t *testing.T) {
	var field [2]byte
	binary.NativeEndian.PutUint16(field[:], htons(arpEtherType))
	if field != [2]byte{0x08, 0x06} {
		t.Fatalf("AF_PACKET protocol field bytes = %x", field)
	}
}
