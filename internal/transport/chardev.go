package transport

import "encoding/binary"

const chardevHeaderLen = 12

// encodeChardevHeader writes the 12-byte chardev frame header into dst.
// Layout: ifindex(4 LE) + MAC(6) + payload length(2 LE).
func encodeChardevHeader(dst []byte, to Addr, payloadLen int) {
	binary.LittleEndian.PutUint32(dst[0:4], uint32(to.Ifindex))
	copy(dst[4:10], to.MAC[:])
	binary.LittleEndian.PutUint16(dst[10:12], uint16(payloadLen))
}

// decodeChardevHeader parses the 12-byte chardev frame header from src.
// Returns the address, payload length, and whether the header was valid.
func decodeChardevHeader(src []byte) (Addr, int, bool) {
	if len(src) < chardevHeaderLen {
		return Addr{}, 0, false
	}
	var a Addr
	a.Ifindex = int32(binary.LittleEndian.Uint32(src[0:4]))
	copy(a.MAC[:], src[4:10])
	payloadLen := int(binary.LittleEndian.Uint16(src[10:12]))
	return a, payloadLen, true
}
