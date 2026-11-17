// Package transport provides the WantasticMesh daemon's syscall-level
// transport and a bounded ppoll event loop. The socket code is Linux-only; the
// address helpers here are pure so they can be unit-tested on any host.
//
// The daemon uses AF_PACKET SOCK_DGRAM sockets with a private EtherType so the
// control plane rides layer 2: it works before IP is configured, stays below the
// bridge, and needs no routing table. The target builds with TinyGo, whose net
// package is unavailable, so all socket calls are raw syscalls.
package transport

// EtherType is the IEEE 802 Local Experimental EtherType 1 (0x88B5) used for
// WantasticMesh control frames. It is distinct from IEEE 1905.1 (0x893A) so the
// two can coexist on the same interface.
const EtherType = 0x88B5

// Addr is a layer-2 socket address: the peer's MAC and the interface it was
// seen on (or should be sent to). Ifindex 0 is the zero value and is never a
// valid Linux ifindex.
type Addr struct {
	MAC     [6]byte
	Ifindex int32
}

// sockaddrLLLen is sizeof(struct sockaddr_ll):
//
//	sll_family(2) sll_protocol(2) sll_ifindex(4) sll_hatype(2)
//	sll_pkttype(1) sll_halen(1) sll_addr(8) = 20 bytes
const sockaddrLLLen = 20

// parseLL decodes a kernel sockaddr_ll into an Addr.
func parseLL(sa []byte) (Addr, bool) {
	if len(sa) < sockaddrLLLen {
		return Addr{}, false
	}
	var a Addr
	a.Ifindex = int32(sa[4]) | int32(sa[5])<<8 | int32(sa[6])<<16 | int32(sa[7])<<24
	halen := sa[11]
	if halen >= 6 {
		copy(a.MAC[:], sa[12:18])
	}
	return a, true
}

// IsZero reports whether the address is the zero value.
func (a Addr) IsZero() bool {
	return a == Addr{}
}

// IsMulticast reports whether the MAC is a multicast address (group bit set).
func (a Addr) IsMulticast() bool {
	return a.MAC[0]&0x01 != 0
}

// Features records which best-effort socket options were successfully applied.
// All features degrade gracefully: a missing capability logs a warning and the
// daemon continues.
type Features struct {
	RxTimestamp bool // SO_TIMESTAMPNS accepted; Recv returns kernel timestamps
	Priority    bool // SO_PRIORITY set for WMM AC_VO
	BusyPollUS  int  // SO_BUSY_POLL microseconds (0 = not set)
	BoundIface  int  // non-zero when bound to a single interface
}
