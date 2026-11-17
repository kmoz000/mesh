//go:build linux

package transport

import (
	"encoding/binary"
	"syscall"
	"testing"
)

func TestHtons(t *testing.T) {
	if got := htons(0x88B5); got != 0xB588 {
		t.Fatalf("htons(0x88B5)=0x%04X want 0xB588", got)
	}
	if got := htons(0x0800); got != 0x0008 {
		t.Fatalf("htons(0x0800)=0x%04X want 0x0008", got)
	}
	if got := htons(0); got != 0 {
		t.Fatalf("htons(0)=0x%04X want 0", got)
	}
}

func TestRingCloseIdempotentLinux(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("cannot open AF_UNIX socket: %v", err)
	}
	r := &Ring{fd: fd}
	if err := r.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if r.fd != -1 {
		t.Fatalf("fd=%d after Close, want -1", r.fd)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestRingRecvNilLinux(t *testing.T) {
	var r *Ring
	_, _, err := r.Recv(make([]byte, 128))
	if err != ErrRingClosed {
		t.Fatalf("Recv on nil: err=%v want ErrRingClosed", err)
	}
}

func TestRingRecvClosedLinux(t *testing.T) {
	r := &Ring{fd: -1}
	_, _, err := r.Recv(make([]byte, 128))
	if err != ErrRingClosed {
		t.Fatalf("Recv on closed: err=%v want ErrRingClosed", err)
	}
}

func TestRingRecvEmptyBufLinux(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("cannot open AF_UNIX socket: %v", err)
	}
	r := &Ring{fd: fd}
	defer r.Close()
	_, _, err = r.Recv(nil)
	if err != syscall.EINVAL {
		t.Fatalf("Recv(nil): err=%v want EINVAL", err)
	}
}

// --- synthetic ring: exercise Recv's block/frame walk without AF_PACKET ---

const (
	testBlockSz = 4096
	testBlockNr = 2
	// Frame layout used by putTestFrame: tpacket3_hdr (0..48), sockaddr_ll
	// (48..68), then the Ethernet header at tp_mac=80 and payload at tp_net=94.
	testMacOff = 80
	testNetOff = 94
)

// syntheticRing builds a Ring over a plain byte slice. The fd is a real
// AF_UNIX socket so the fd>=0 guard passes; it is closed directly because
// Close would try to munmap the non-mmapped slice.
func syntheticRing(t *testing.T) *Ring {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("cannot open AF_UNIX socket: %v", err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	return &Ring{
		fd:      fd,
		ring:    make([]byte, testBlockSz*testBlockNr),
		blockNr: testBlockNr,
		blockSz: testBlockSz,
	}
}

func (r *Ring) testBlock(i int) []byte { return r.ring[i*r.blockSz : (i+1)*r.blockSz] }

// putTestFrame writes a tpacket3_hdr + sockaddr_ll + Ethernet header + payload
// at off within block. nextOff is tp_next_offset (0 for the last frame).
func putTestFrame(block []byte, off int, nextOff uint32, src Addr, payload []byte) {
	f := block[off:]
	binary.NativeEndian.PutUint32(f[tp3NextOffsetOff:], nextOff)
	binary.NativeEndian.PutUint32(f[tp3SnaplenOff:], uint32(14+len(payload)))
	binary.NativeEndian.PutUint32(f[16:], uint32(14+len(payload))) // tp_len
	binary.NativeEndian.PutUint16(f[tp3MacOff:], testMacOff)
	binary.NativeEndian.PutUint16(f[tp3NetOff:], testNetOff)
	// sockaddr_ll
	sa := f[tp3SockaddrOff : tp3SockaddrOff+sockaddrLLLen]
	binary.NativeEndian.PutUint16(sa[0:], syscall.AF_PACKET)
	sa[4], sa[5], sa[6], sa[7] = byte(src.Ifindex), byte(src.Ifindex>>8), byte(src.Ifindex>>16), byte(src.Ifindex>>24)
	sa[11] = 6
	copy(sa[12:18], src.MAC[:])
	// Ethernet header: dst, src, type
	copy(f[testMacOff+6:testMacOff+12], src.MAC[:])
	f[testMacOff+12], f[testMacOff+13] = 0x88, 0xB5
	copy(f[testNetOff:], payload)
}

func putTestBlockDesc(block []byte, status, numPkts, firstOff uint32) {
	binary.NativeEndian.PutUint32(block[bdBlockStatusOff:], status)
	binary.NativeEndian.PutUint32(block[bdNumPktsOff:], numPkts)
	binary.NativeEndian.PutUint32(block[bdFirstPktOff:], firstOff)
}

func TestRingRecvWalksBlockAndReleases(t *testing.T) {
	r := syntheticRing(t)
	b0 := r.testBlock(0)
	src1 := Addr{Ifindex: 7, MAC: [6]byte{0x02, 1, 1, 1, 1, 1}}
	src2 := Addr{Ifindex: 7, MAC: [6]byte{0x02, 2, 2, 2, 2, 2}}
	putTestFrame(b0, bdLen, 256, src1, []byte("first"))
	putTestFrame(b0, bdLen+256, 0, src2, []byte("2nd"))
	putTestBlockDesc(b0, tpStatusUser, 2, bdLen)

	buf := make([]byte, 64)
	n, from, err := r.Recv(buf)
	if err != nil || n != 5 || string(buf[:n]) != "first" || from != src1 {
		t.Fatalf("frame 1: n=%d buf=%q from=%+v err=%v", n, buf[:n], from, err)
	}
	if binary.NativeEndian.Uint32(b0[bdBlockStatusOff:]) != tpStatusUser {
		t.Fatal("block released to kernel before its last frame was read")
	}
	n, from, err = r.Recv(buf)
	if err != nil || n != 3 || string(buf[:n]) != "2nd" || from != src2 {
		t.Fatalf("frame 2: n=%d buf=%q from=%+v err=%v", n, buf[:n], from, err)
	}
	if binary.NativeEndian.Uint32(b0[bdBlockStatusOff:]) != tpStatusKernel {
		t.Fatal("block not handed back to the kernel after its last frame")
	}
	if r.cursor != 1 || r.framesRem != 0 {
		t.Fatalf("cursor=%d framesRem=%d want 1/0", r.cursor, r.framesRem)
	}
	if _, _, err := r.Recv(buf); err != syscall.EAGAIN {
		t.Fatalf("empty ring: err=%v want EAGAIN", err)
	}

	// Block 1 becomes ready with one frame; the cursor must wrap to 0 after.
	b1 := r.testBlock(1)
	putTestFrame(b1, bdLen, 0, src1, []byte("wrap"))
	putTestBlockDesc(b1, tpStatusUser|0x20, 1, bdLen) // timer-retired flag set too
	n, _, err = r.Recv(buf)
	if err != nil || string(buf[:n]) != "wrap" {
		t.Fatalf("block 1: n=%d buf=%q err=%v", n, buf[:n], err)
	}
	if r.cursor != 0 {
		t.Fatalf("cursor=%d want 0 after wrap", r.cursor)
	}
}

func TestRingRecvTruncatesToBuf(t *testing.T) {
	r := syntheticRing(t)
	b0 := r.testBlock(0)
	putTestFrame(b0, bdLen, 0, Addr{Ifindex: 1}, []byte("0123456789"))
	putTestBlockDesc(b0, tpStatusUser, 1, bdLen)
	buf := make([]byte, 4)
	n, _, err := r.Recv(buf)
	if err != nil || n != 4 || string(buf) != "0123" {
		t.Fatalf("n=%d buf=%q err=%v", n, buf, err)
	}
}

func TestRingRecvSkipsEmptyBlock(t *testing.T) {
	r := syntheticRing(t)
	putTestBlockDesc(r.testBlock(0), tpStatusUser, 0, bdLen) // USER but no packets
	if _, _, err := r.Recv(make([]byte, 64)); err != syscall.EAGAIN {
		t.Fatalf("err=%v want EAGAIN", err)
	}
	if binary.NativeEndian.Uint32(r.testBlock(0)[bdBlockStatusOff:]) != tpStatusKernel {
		t.Fatal("empty block not released")
	}
	if r.cursor != 1 {
		t.Fatalf("cursor=%d want 1", r.cursor)
	}
}

func TestRingRecvCorruptFrameReleasesBlock(t *testing.T) {
	r := syntheticRing(t)
	b0 := r.testBlock(0)
	// first packet offset points past the block end minus header
	putTestBlockDesc(b0, tpStatusUser, 1, uint32(testBlockSz-8))
	if _, _, err := r.Recv(make([]byte, 64)); err == nil {
		t.Fatal("corrupt frame header should error")
	}
	if binary.NativeEndian.Uint32(b0[bdBlockStatusOff:]) != tpStatusKernel {
		t.Fatal("corrupt block not released")
	}
	if r.cursor != 1 {
		t.Fatalf("cursor=%d want 1", r.cursor)
	}
	// The ring keeps working on the next block.
	b1 := r.testBlock(1)
	putTestFrame(b1, bdLen, 0, Addr{Ifindex: 1}, []byte("ok"))
	putTestBlockDesc(b1, tpStatusUser, 1, bdLen)
	buf := make([]byte, 8)
	n, _, err := r.Recv(buf)
	if err != nil || string(buf[:n]) != "ok" {
		t.Fatalf("after corrupt block: n=%d buf=%q err=%v", n, buf[:n], err)
	}
}

func TestRingRecvPayloadOutOfBounds(t *testing.T) {
	r := syntheticRing(t)
	b0 := r.testBlock(0)
	putTestFrame(b0, bdLen, 0, Addr{Ifindex: 1}, []byte("x"))
	// tp_net beyond tp_mac+snaplen makes payStart > payEnd.
	binary.NativeEndian.PutUint16(b0[bdLen+tp3NetOff:], 200)
	putTestBlockDesc(b0, tpStatusUser, 1, bdLen)
	if _, _, err := r.Recv(make([]byte, 64)); err == nil {
		t.Fatal("out-of-bounds payload should error")
	}
	// It was the block's only frame, so the block must be released.
	if binary.NativeEndian.Uint32(b0[bdBlockStatusOff:]) != tpStatusKernel {
		t.Fatal("block not released after bad frame")
	}
}

func BenchmarkHtons(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = htons(0x88B5)
	}
}
