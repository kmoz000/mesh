package transport

import (
	"encoding/binary"
	"testing"
)

func TestParseLL(t *testing.T) {
	// sockaddr_ll uses native order for family, ifindex and hardware type,
	// network order for EtherType, and bytes for packet type and MAC.
	// addr=aa:bb:cc:dd:ee:ff 00 00
	sa := make([]byte, sockaddrLLLen)
	binary.NativeEndian.PutUint16(sa[0:2], 17) // AF_PACKET
	sa[2], sa[3] = 0x88, 0xB5                  // protocol BE
	binary.NativeEndian.PutUint32(sa[4:8], 3)  // native ifindex
	binary.NativeEndian.PutUint16(sa[8:10], 1) // Ethernet
	sa[10] = 0                                 // pkttype
	sa[11] = 6                                 // halen
	sa[12], sa[13], sa[14] = 0xaa, 0xbb, 0xcc  // addr
	sa[15], sa[16], sa[17] = 0xdd, 0xee, 0xff
	got, ok := parseLL(sa)
	if !ok {
		t.Fatal("parseLL returned !ok on a full buffer")
	}
	if got.Ifindex != 3 {
		t.Fatalf("ifindex=%d want 3", got.Ifindex)
	}
	want := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if got.MAC != want {
		t.Fatalf("MAC=%x want %x", got.MAC, want)
	}
}

func TestParseLLShortBuffer(t *testing.T) {
	if _, ok := parseLL(make([]byte, sockaddrLLLen-1)); ok {
		t.Fatal("parseLL accepted a short buffer")
	}
}

func TestAddrIsZero(t *testing.T) {
	if !(Addr{}).IsZero() {
		t.Fatal("zero Addr should report IsZero")
	}
	if (Addr{Ifindex: 1}).IsZero() {
		t.Fatal("non-zero Addr should not report IsZero")
	}
}

func TestAddrIsMulticast(t *testing.T) {
	uni := Addr{MAC: [6]byte{0x02, 0x03, 0x7f, 0x12, 0xcd, 0xce}}
	if uni.IsMulticast() {
		t.Fatal("unicast MAC should not report IsMulticast")
	}
	mcast := Addr{MAC: [6]byte{0x03, 0x57, 0x4d, 0x53, 0x48, 0x01}}
	if !mcast.IsMulticast() {
		t.Fatal("multicast MAC should report IsMulticast")
	}
}
