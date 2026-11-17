//go:build linux

package transport

import (
	"fmt"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	siocgifindex = 0x8933
	ringFrameSz  = 2048 // conventional frame size, multiple of TPACKET_ALIGNMENT(16)
)

// OpenRing creates a TPACKET_V3 AF_PACKET mmap ring bound to the named
// interface. blockSize must be a multiple of the page size; blockCount is the
// number of blocks in the ring. The ring receives frames matching ethertype.
func OpenRing(ifname string, ethertype uint16, blockSize, blockCount int) (*Ring, error) {
	if ifname == "" || len(ifname) >= 16 {
		return nil, fmt.Errorf("open ring: invalid interface name %q", ifname)
	}
	if blockSize <= 0 || blockSize%syscall.Getpagesize() != 0 {
		return nil, fmt.Errorf("open ring: blockSize %d not a page-size multiple", blockSize)
	}
	if blockCount <= 0 {
		return nil, fmt.Errorf("open ring: blockCount must be > 0")
	}
	if blockSize%ringFrameSz != 0 {
		return nil, fmt.Errorf("open ring: blockSize %d not a multiple of frame size %d", blockSize, ringFrameSz)
	}

	proto := htons(ethertype)
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(proto))
	if err != nil {
		return nil, fmt.Errorf("open ring: AF_PACKET socket: %w", err)
	}

	// PACKET_VERSION must precede PACKET_RX_RING.
	if err := syscall.SetsockoptInt(fd, solPacket, packetVersion, tpacketV3); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("open ring: set TPACKET_V3: %w", err)
	}

	framesPerBlock := blockSize / ringFrameSz
	req := tpacketReq3{
		BlockSize:    uint32(blockSize),
		BlockNr:      uint32(blockCount),
		FrameSize:    ringFrameSz,
		FrameNr:      uint32(framesPerBlock * blockCount),
		RetireBlkTov: 10, // ms; retire incomplete blocks after 10 ms
	}
	raw := marshalTpacketReq3(&req)
	if err := syscall.SetsockoptString(fd, solPacket, packetRxRing, string(raw[:])); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("open ring: set PACKET_RX_RING: %w", err)
	}

	totalSz := blockSize * blockCount
	ring, err := syscall.Mmap(fd, 0, totalSz, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("open ring: mmap: %w", err)
	}

	ifindex, err := ifnameToIndex(fd, ifname)
	if err != nil {
		syscall.Munmap(ring)
		syscall.Close(fd)
		return nil, fmt.Errorf("open ring: resolve %q: %w", ifname, err)
	}

	sa := &syscall.SockaddrLinklayer{
		Protocol: proto,
		Ifindex:  ifindex,
	}
	if err := syscall.Bind(fd, sa); err != nil {
		syscall.Munmap(ring)
		syscall.Close(fd)
		return nil, fmt.Errorf("open ring: bind: %w", err)
	}

	return &Ring{
		fd:       fd,
		ring:     ring,
		blockNr:  blockCount,
		blockSz:  blockSize,
		protocol: proto,
	}, nil
}

// Recv reads the next frame from the ring into buf. It returns the payload
// length (Ethernet header stripped), the source address, and an error. When
// no frames are ready, it returns syscall.EAGAIN so the caller can go back
// to ppoll. The payload starts at tp_net (after the Ethernet header) and
// extends to tp_mac + tp_snaplen, matching Raw.Recv's payload-only contract.
// A payload longer than buf is truncated to len(buf) without indication;
// size buf for the largest control frame (ringFrameSz is a safe bound).
// Ring is not safe for concurrent use: Recv and Close must run on the
// single event-loop goroutine.
func (r *Ring) Recv(buf []byte) (int, Addr, error) {
	if r == nil || r.fd < 0 {
		return 0, Addr{}, ErrRingClosed
	}
	if len(buf) == 0 {
		return 0, Addr{}, syscall.EINVAL
	}

	for {
		if r.framesRem > 0 {
			return r.readFrame(buf)
		}

		block := r.ring[r.cursor*r.blockSz : (r.cursor+1)*r.blockSz]
		statusPtr := (*uint32)(unsafe.Pointer(&block[bdBlockStatusOff]))
		status := atomic.LoadUint32(statusPtr)

		if status&tpStatusUser == 0 {
			return 0, Addr{}, syscall.EAGAIN
		}

		_, numPkts, firstOff, ok := parseBlockDesc(block)
		if !ok || numPkts == 0 || int(firstOff) >= r.blockSz {
			r.releaseBlock(block)
			continue
		}

		r.frameOff = int(firstOff)
		r.framesRem = int(numPkts)
	}
}

func (r *Ring) readFrame(buf []byte) (int, Addr, error) {
	block := r.ring[r.cursor*r.blockSz : (r.cursor+1)*r.blockSz]

	nextOff, snaplen, macPos, netPos, ok := parseFrameHdr(block, r.frameOff)
	if !ok {
		r.framesRem = 0
		r.releaseBlock(block)
		return 0, Addr{}, fmt.Errorf("ring: corrupt frame header at block %d offset %d", r.cursor, r.frameOff)
	}

	// Payload starts at tp_net (past the Ethernet header); length is
	// tp_mac + tp_snaplen − tp_net.
	payStart := r.frameOff + int(netPos)
	payEnd := r.frameOff + int(macPos) + int(snaplen)
	if payEnd > len(block) {
		payEnd = len(block)
	}
	if payStart > payEnd || payStart > len(block) {
		r.advanceFrame(block, nextOff)
		return 0, Addr{}, fmt.Errorf("ring: frame payload out of bounds")
	}

	n := copy(buf, block[payStart:payEnd])

	// sockaddr_ll sits right after the tpacket3_hdr
	var from Addr
	saStart := r.frameOff + tp3SockaddrOff
	if saStart+sockaddrLLLen <= len(block) {
		from, _ = parseLL(block[saStart : saStart+sockaddrLLLen])
	}

	r.advanceFrame(block, nextOff)
	return n, from, nil
}

func (r *Ring) advanceFrame(block []byte, nextOff uint32) {
	r.framesRem--
	if r.framesRem <= 0 {
		r.releaseBlock(block)
		return
	}
	if nextOff == 0 {
		r.framesRem = 0
		r.releaseBlock(block)
		return
	}
	r.frameOff += int(nextOff)
}

func (r *Ring) releaseBlock(block []byte) {
	statusPtr := (*uint32)(unsafe.Pointer(&block[bdBlockStatusOff]))
	atomic.StoreUint32(statusPtr, tpStatusKernel)
	r.cursor = (r.cursor + 1) % r.blockNr
	r.frameOff = 0
	r.framesRem = 0
}

// Fd returns the underlying file descriptor for ppoll integration.
func (r *Ring) Fd() int {
	if r == nil {
		return -1
	}
	return r.fd
}

// Close releases the mmap region and closes the socket. Safe to call more
// than once or on nil.
func (r *Ring) Close() error {
	if r == nil || r.fd < 0 {
		return nil
	}
	var firstErr error
	if r.ring != nil {
		if err := syscall.Munmap(r.ring); err != nil {
			firstErr = err
		}
		r.ring = nil
	}
	if err := syscall.Close(r.fd); err != nil && firstErr == nil {
		firstErr = err
	}
	r.fd = -1
	return firstErr
}

// ifnameToIndex resolves an interface name to its ifindex via SIOCGIFINDEX.
func ifnameToIndex(fd int, name string) (int, error) {
	var ifr [40]byte
	copy(ifr[:16], name)
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(fd),
		siocgifindex,
		uintptr(unsafe.Pointer(&ifr[0])),
	)
	if errno != 0 {
		return 0, errno
	}
	idx := *(*int32)(unsafe.Pointer(&ifr[16]))
	return int(idx), nil
}
