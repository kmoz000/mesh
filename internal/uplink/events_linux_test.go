//go:build linux

package uplink

import (
	"encoding/binary"
	"net/netip"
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

func TestWithdrawnServiceIndex(t *testing.T) {
	dst := netip.MustParseAddr("198.18.88.1")
	for _, tc := range []struct {
		name          string
		kind          uint16
		prefix, table byte
		tableAttr     uint32
		host          netip.Addr
		want          int
	}{
		{"exact main-table withdrawal", syscall.RTM_DELROUTE, 32, 254, 254, dst, 7},
		{"other table", syscall.RTM_DELROUTE, 32, 254, 511, dst, 0},
		{"overlapping subnet", syscall.RTM_DELROUTE, 24, 254, 254, dst, 0},
		{"other /32", syscall.RTM_DELROUTE, 32, 254, 254, dst.Next(), 0},
		{"new or replaced route", syscall.RTM_NEWROUTE, 32, 254, 254, dst, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := make([]byte, syscall.NLMSG_HDRLEN+syscall.SizeofRtMsg)
			binary.NativeEndian.PutUint16(packet[4:], tc.kind)
			msg := packet[syscall.NLMSG_HDRLEN:]
			msg[0], msg[1], msg[4], msg[7] = syscall.AF_INET, tc.prefix, tc.table, syscall.RTN_UNICAST
			attr := func(kind uint16, val []byte) {
				packet = binary.NativeEndian.AppendUint16(packet, 8)
				packet = binary.NativeEndian.AppendUint16(packet, kind)
				packet = append(packet, val...)
			}
			attr(syscall.RTA_OIF, binary.NativeEndian.AppendUint32(nil, 7))
			attr(syscall.RTA_TABLE, binary.NativeEndian.AppendUint32(nil, tc.tableAttr))
			attr(syscall.RTA_DST, tc.host.AsSlice())
			binary.NativeEndian.PutUint32(packet, uint32(len(packet)))
			if got := withdrawnServiceIndex(packet, dst); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
