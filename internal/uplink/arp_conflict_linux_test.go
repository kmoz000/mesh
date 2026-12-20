//go:build linux

package uplink

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestARPConflictProbeFrames(t *testing.T) {
	own := net.HardwareAddr{2, 1, 2, 3, 4, 5}
	remote := net.HardwareAddr{2, 6, 7, 8, 9, 10}
	target := [4]byte{192, 168, 200, 1}
	request := buildARPProbe(own, target)
	if binary.BigEndian.Uint16(request[20:22]) != 1 || request[12] != 0x08 || request[13] != 0x06 ||
		request[28] != 0 || request[29] != 0 || request[30] != 0 || request[31] != 0 ||
		request[38] != 192 || arpReplyConflicts(request[:], own, target) {
		t.Fatalf("malformed or self-matched ARP request: %x", request)
	}
	reply := request
	copy(reply[6:12], remote)
	binary.BigEndian.PutUint16(reply[20:22], 2)
	copy(reply[22:28], remote)
	copy(reply[28:32], target[:])
	copy(reply[32:38], own)
	for i := 38; i < 42; i++ {
		reply[i] = 0
	}
	if !arpReplyConflicts(reply[:], own, target) {
		t.Fatal("missed foreign host advertising the bridge's own IPv4 address")
	}
	bad := reply
	bad[29]++
	if arpReplyConflicts(bad[:], own, target) {
		t.Fatal("accepted another IPv4 address")
	}
	bad = reply
	copy(bad[22:28], own)
	copy(bad[6:12], own)
	if arpReplyConflicts(bad[:], own, target) {
		t.Fatal("accepted own reply")
	}
	bad = reply
	bad[6]++
	if arpReplyConflicts(bad[:], own, target) {
		t.Fatal("accepted mismatched Ethernet and ARP sender")
	}
}
