package transport

import (
	"encoding/binary"
	"testing"
	"unsafe"
)

func TestTpacketReq3Size(t *testing.T) {
	if tpacketReq3Len != 28 {
		t.Fatalf("tpacketReq3Len=%d want 28", tpacketReq3Len)
	}
}

func TestMarshalTpacketReq3(t *testing.T) {
	req := &tpacketReq3{
		BlockSize:      65536,
		BlockNr:        4,
		FrameSize:      2048,
		FrameNr:        128,
		RetireBlkTov:   10,
		SizeofPriv:     0,
		FeatureReqWord: 0,
	}
	b := marshalTpacketReq3(req)
	if binary.NativeEndian.Uint32(b[0:4]) != 65536 {
		t.Fatal("BlockSize mismatch")
	}
	if binary.NativeEndian.Uint32(b[4:8]) != 4 {
		t.Fatal("BlockNr mismatch")
	}
	if binary.NativeEndian.Uint32(b[8:12]) != 2048 {
		t.Fatal("FrameSize mismatch")
	}
	if binary.NativeEndian.Uint32(b[12:16]) != 128 {
		t.Fatal("FrameNr mismatch")
	}
	if binary.NativeEndian.Uint32(b[16:20]) != 10 {
		t.Fatal("RetireBlkTov mismatch")
	}
	if binary.NativeEndian.Uint32(b[20:24]) != 0 {
		t.Fatal("SizeofPriv mismatch")
	}
	if binary.NativeEndian.Uint32(b[24:28]) != 0 {
		t.Fatal("FeatureReqWord mismatch")
	}
}

func TestMarshalTpacketReq3RoundTrip(t *testing.T) {
	req := &tpacketReq3{
		BlockSize:    131072,
		BlockNr:      8,
		FrameSize:    2048,
		FrameNr:      512,
		RetireBlkTov: 50,
	}
	b := marshalTpacketReq3(req)
	got := tpacketReq3{
		BlockSize:      binary.NativeEndian.Uint32(b[0:4]),
		BlockNr:        binary.NativeEndian.Uint32(b[4:8]),
		FrameSize:      binary.NativeEndian.Uint32(b[8:12]),
		FrameNr:        binary.NativeEndian.Uint32(b[12:16]),
		RetireBlkTov:   binary.NativeEndian.Uint32(b[16:20]),
		SizeofPriv:     binary.NativeEndian.Uint32(b[20:24]),
		FeatureReqWord: binary.NativeEndian.Uint32(b[24:28]),
	}
	if got != *req {
		t.Fatalf("round-trip mismatch: got %+v want %+v", got, *req)
	}
}

func TestParseBlockDesc(t *testing.T) {
	block := make([]byte, 4096)
	binary.NativeEndian.PutUint32(block[bdBlockStatusOff:], tpStatusUser)
	binary.NativeEndian.PutUint32(block[bdNumPktsOff:], 3)
	binary.NativeEndian.PutUint32(block[bdFirstPktOff:], bdLen)

	status, numPkts, firstOff, ok := parseBlockDesc(block)
	if !ok {
		t.Fatal("parseBlockDesc returned !ok")
	}
	if status != tpStatusUser {
		t.Fatalf("status=%d want %d", status, tpStatusUser)
	}
	if numPkts != 3 {
		t.Fatalf("numPkts=%d want 3", numPkts)
	}
	if firstOff != bdLen {
		t.Fatalf("firstOff=%d want %d", firstOff, bdLen)
	}
}

func TestParseBlockDescShort(t *testing.T) {
	if _, _, _, ok := parseBlockDesc(make([]byte, bdLen-1)); ok {
		t.Fatal("should reject short buffer")
	}
}

func TestParseBlockDescTimerRetired(t *testing.T) {
	// Kernel ORs in TP_STATUS_BLK_TMO (0x20) on timer-retired blocks.
	block := make([]byte, 4096)
	binary.NativeEndian.PutUint32(block[bdBlockStatusOff:], tpStatusUser|0x20)
	binary.NativeEndian.PutUint32(block[bdNumPktsOff:], 1)
	binary.NativeEndian.PutUint32(block[bdFirstPktOff:], bdLen)

	status, _, _, ok := parseBlockDesc(block)
	if !ok {
		t.Fatal("parseBlockDesc returned !ok")
	}
	if status&tpStatusUser == 0 {
		t.Fatal("timer-retired block should still have TP_STATUS_USER set")
	}
}

func TestParseFrameHdr(t *testing.T) {
	frame := make([]byte, tp3HdrLen+sockaddrLLLen+256)
	binary.NativeEndian.PutUint32(frame[tp3NextOffsetOff:], 128)
	binary.NativeEndian.PutUint32(frame[tp3SnaplenOff:], 100)
	binary.NativeEndian.PutUint16(frame[tp3MacOff:], tp3HdrLen)
	binary.NativeEndian.PutUint16(frame[tp3NetOff:], tp3HdrLen+14) // past Ethernet header

	nextOff, snaplen, macOff, netOff, ok := parseFrameHdr(frame, 0)
	if !ok {
		t.Fatal("parseFrameHdr returned !ok")
	}
	if nextOff != 128 {
		t.Fatalf("nextOff=%d want 128", nextOff)
	}
	if snaplen != 100 {
		t.Fatalf("snaplen=%d want 100", snaplen)
	}
	if macOff != tp3HdrLen {
		t.Fatalf("macOff=%d want %d", macOff, tp3HdrLen)
	}
	if netOff != tp3HdrLen+14 {
		t.Fatalf("netOff=%d want %d", netOff, tp3HdrLen+14)
	}
}

func TestParseFrameHdrShort(t *testing.T) {
	if _, _, _, _, ok := parseFrameHdr(make([]byte, tp3HdrLen-1), 0); ok {
		t.Fatal("should reject short buffer")
	}
}

func TestParseFrameHdrNegativeOffset(t *testing.T) {
	if _, _, _, _, ok := parseFrameHdr(make([]byte, 256), -1); ok {
		t.Fatal("should reject negative offset")
	}
}

func TestRingCloseIdempotent(t *testing.T) {
	r := &Ring{fd: -1}
	if err := r.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestRingCloseNil(t *testing.T) {
	var r *Ring
	if err := r.Close(); err != nil {
		t.Fatalf("Close on nil: %v", err)
	}
}

func TestRingFdNil(t *testing.T) {
	var r *Ring
	if r.Fd() != -1 {
		t.Fatalf("Fd on nil=%d want -1", r.Fd())
	}
}

func TestRingRecvNil(t *testing.T) {
	var r *Ring
	_, _, err := r.Recv(make([]byte, 128))
	if err == nil {
		t.Fatal("Recv on nil should return an error")
	}
}

func TestRingRecvClosed(t *testing.T) {
	r := &Ring{fd: -1}
	_, _, err := r.Recv(make([]byte, 128))
	if err == nil {
		t.Fatal("Recv on closed should return an error")
	}
}

func TestRingStructSize(t *testing.T) {
	// Verify tpacketReq3 fields are contiguous 7 × uint32.
	var req tpacketReq3
	if unsafe.Sizeof(req) != uintptr(tpacketReq3Len) {
		t.Fatalf("sizeof(tpacketReq3)=%d want %d", unsafe.Sizeof(req), tpacketReq3Len)
	}
}

func BenchmarkMarshalTpacketReq3(b *testing.B) {
	b.ReportAllocs()
	req := &tpacketReq3{
		BlockSize:    65536,
		BlockNr:      4,
		FrameSize:    2048,
		FrameNr:      128,
		RetireBlkTov: 10,
	}
	for i := 0; i < b.N; i++ {
		_ = marshalTpacketReq3(req)
	}
}

func BenchmarkParseBlockDesc(b *testing.B) {
	b.ReportAllocs()
	block := make([]byte, 4096)
	binary.NativeEndian.PutUint32(block[bdBlockStatusOff:], tpStatusUser)
	binary.NativeEndian.PutUint32(block[bdNumPktsOff:], 5)
	binary.NativeEndian.PutUint32(block[bdFirstPktOff:], bdLen)
	for i := 0; i < b.N; i++ {
		parseBlockDesc(block)
	}
}

func BenchmarkParseFrameHdr(b *testing.B) {
	b.ReportAllocs()
	frame := make([]byte, 256)
	binary.NativeEndian.PutUint32(frame[tp3NextOffsetOff:], 128)
	binary.NativeEndian.PutUint32(frame[tp3SnaplenOff:], 100)
	binary.NativeEndian.PutUint16(frame[tp3MacOff:], tp3HdrLen)
	binary.NativeEndian.PutUint16(frame[tp3NetOff:], tp3HdrLen+14)
	for i := 0; i < b.N; i++ {
		parseFrameHdr(frame, 0)
	}
}
