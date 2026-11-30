//go:build linux

package uplink

import (
	"encoding/binary"
	"syscall"
	"testing"
)

func TestWiredLossIndex(t *testing.T) {
	for _, tc := range []struct {
		name            string
		kind            uint16
		family, carrier byte
		ifname          string
		want            int
	}{
		{"wired carrier loss", syscall.RTM_NEWLINK, 0, 0, "test0", 6},
		{"carrier up", syscall.RTM_NEWLINK, 0, 1, "test0", 0},
		{"other port", syscall.RTM_NEWLINK, 0, 0, "test01", 0},
		{"bridge event", syscall.RTM_NEWLINK, syscall.AF_BRIDGE, 0, "test0", 0},
		{"delete", syscall.RTM_DELLINK, 0, 0, "test0", 0},
		{"missing carrier", syscall.RTM_NEWLINK, 0, 2, "test0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := make([]byte, 32)
			binary.NativeEndian.PutUint16(b[4:], tc.kind)
			b[16] = tc.family
			binary.NativeEndian.PutUint32(b[20:], 6)
			attr := func(typ uint16, v []byte) {
				n := len(v) + 4
				a := make([]byte, (n+3)&^3)
				binary.NativeEndian.PutUint16(a, uint16(n))
				binary.NativeEndian.PutUint16(a[2:], typ)
				copy(a[4:], v)
				b = append(b, a...)
			}
			attr(syscall.IFLA_IFNAME, append([]byte(tc.ifname), 0))
			if tc.carrier < 2 {
				attr(33, []byte{tc.carrier})
			}
			binary.NativeEndian.PutUint32(b, uint32(len(b)))
			if got := wiredLossIndex(b, "test0"); got != tc.want {
				t.Fatalf("ifindex %d", got)
			}
			if got := wiredLossIndex(b[:len(b)-1], "test0"); got != 0 {
				t.Fatal("accepted truncated message")
			}
		})
	}
}
