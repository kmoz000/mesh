package transport

import (
	"encoding/binary"
	"errors"
)

var ErrRingClosed = errors.New("transport: ring closed")

const (
	tpacketV3     = 2
	packetRxRing  = 5
	packetVersion = 10
	solPacket     = 263

	tpStatusKernel = 0
	tpStatusUser   = 1 << 0
)

// Ring is a TPACKET_V3 AF_PACKET mmap ring for zero-copy frame reception.
type Ring struct {
	fd       int
	ring     []byte
	blockNr  int
	blockSz  int
	cursor   int    // current block index
	protocol uint16 // network byte order

	// frame-iteration state within the current block
	frameOff int // byte offset of the next frame inside the current block
	framesRem int // frames remaining in the current block
}

// tpacketReq3 is struct tpacket_req3 — 28 bytes, 7 × uint32.
type tpacketReq3 struct {
	BlockSize      uint32
	BlockNr        uint32
	FrameSize      uint32
	FrameNr        uint32
	RetireBlkTov   uint32
	SizeofPriv     uint32
	FeatureReqWord uint32
}

const tpacketReq3Len = 28

// marshalTpacketReq3 encodes the struct into 28 bytes, native byte order.
func marshalTpacketReq3(r *tpacketReq3) [tpacketReq3Len]byte {
	var b [tpacketReq3Len]byte
	binary.NativeEndian.PutUint32(b[0:4], r.BlockSize)
	binary.NativeEndian.PutUint32(b[4:8], r.BlockNr)
	binary.NativeEndian.PutUint32(b[8:12], r.FrameSize)
	binary.NativeEndian.PutUint32(b[12:16], r.FrameNr)
	binary.NativeEndian.PutUint32(b[16:20], r.RetireBlkTov)
	binary.NativeEndian.PutUint32(b[20:24], r.SizeofPriv)
	binary.NativeEndian.PutUint32(b[24:28], r.FeatureReqWord)
	return b
}

// Block descriptor layout (tpacket_hdr_v1 inside tpacket_block_desc):
//   +0  version (u32)
//   +4  offset_to_priv (u32)
//   +8  block_status (u32, at hdr+8 relative to block start)
//  +12  num_pkts (u32)
//  +16  offset_to_first_pkt (u32)
//  +20  blk_len (u32)
//  +24  seq_num (u64)
//  +32  ts_first_pkt sec (u32) + nsec (u32)
//  +40  ts_last_pkt sec (u32) + nsec (u32)
//  Total: 48 bytes.
const (
	bdBlockStatusOff  = 8
	bdNumPktsOff      = 12
	bdFirstPktOff     = 16
	bdLen             = 48
)

// tpacket3_hdr layout (48 bytes, then TPACKET_ALIGN'd to 48):
//   +0  tp_next_offset (u32)
//   +4  tp_sec (u32)
//   +8  tp_nsec (u32)
//  +12  tp_snaplen (u32)
//  +16  tp_len (u32)
//  +20  tp_status (u32)
//  +24  tp_mac (u16)
//  +26  tp_net (u16)
//  +28  union hv1 (20 bytes)
//  Total: 48 bytes.
// sockaddr_ll starts at TPACKET_ALIGN(sizeof(tpacket3_hdr)) = 48.
const (
	tp3NextOffsetOff = 0
	tp3SnaplenOff    = 12
	tp3MacOff        = 24
	tp3NetOff        = 26
	tp3HdrLen        = 48
	tp3SockaddrOff   = 48 // TPACKET_ALIGN(48)
)

// parseBlockDesc reads the block descriptor at the start of block.
// Returns block status, number of packets, and offset to first packet.
func parseBlockDesc(block []byte) (status uint32, numPkts uint32, firstOff uint32, ok bool) {
	if len(block) < bdLen {
		return 0, 0, 0, false
	}
	status = binary.NativeEndian.Uint32(block[bdBlockStatusOff:])
	numPkts = binary.NativeEndian.Uint32(block[bdNumPktsOff:])
	firstOff = binary.NativeEndian.Uint32(block[bdFirstPktOff:])
	return status, numPkts, firstOff, true
}

// parseFrameHdr reads a tpacket3_hdr at the given offset within a block.
// Returns tp_next_offset, tp_snaplen, tp_mac, tp_net.
func parseFrameHdr(block []byte, off int) (nextOff uint32, snaplen uint32, macOff uint16, netOff uint16, ok bool) {
	end := off + tp3HdrLen
	if off < 0 || end > len(block) {
		return 0, 0, 0, 0, false
	}
	f := block[off:]
	nextOff = binary.NativeEndian.Uint32(f[tp3NextOffsetOff:])
	snaplen = binary.NativeEndian.Uint32(f[tp3SnaplenOff:])
	macOff = binary.NativeEndian.Uint16(f[tp3MacOff:])
	netOff = binary.NativeEndian.Uint16(f[tp3NetOff:])
	return nextOff, snaplen, macOff, netOff, true
}
