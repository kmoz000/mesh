// cmsg.go — control-message and timespec parsers, pure Go, testable on any host.

package transport

import "time"

// cmsg header layout: Len(8) Level(4) Type(4) followed by data. LP64/arm64.
const (
	cmsghdrLen = 16 // sizeof(struct cmsghdr) on LP64

	// cmsgAlign rounds up to the nearest 8-byte boundary (LP64 alignment).
	cmsgAlignMask = 7
)

func cmsgAlign(n int) int { return (n + cmsgAlignMask) &^ cmsgAlignMask }

// ParseTimestampNS walks one control-message buffer for an SCM_TIMESTAMPNS
// payload (a struct timespec: int64 sec + int64 nsec on LP64). Returns the
// parsed time.Time and true when found, or the zero value and false otherwise.
// level and typ are the expected SOL_SOCKET and SCM_TIMESTAMPNS constants —
// passed in so this file stays platform-neutral.
func ParseTimestampNS(buf []byte, level, typ int32) (time.Time, bool) {
	for len(buf) >= cmsghdrLen {
		cLen := int(nativeU64(buf[0:8]))
		if cLen < cmsghdrLen || cLen > len(buf) {
			break
		}
		cLevel := int32(nativeU32(buf[8:12]))
		cType := int32(nativeU32(buf[12:16]))
		data := buf[cmsghdrLen:cLen]
		if cLevel == level && cType == typ && len(data) >= 16 {
			sec := int64(nativeU64(data[0:8]))
			nsec := int64(nativeU64(data[8:16]))
			return time.Unix(sec, nsec), true
		}
		buf = buf[cmsgAlign(cLen):]
	}
	return time.Time{}, false
}

// nativeU64 reads a uint64 in the host's native byte order. The kernel writes
// control messages in native order, and so does the struct timespec.
func nativeU64(b []byte) uint64 {
	_ = b[7]
	// Detect endianness at compile time via a constant that the compiler folds.
	const isLittle = ^uint8(0x01)&0x01 == 0
	if isLittle {
		return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
			uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
	}
	return uint64(b[7]) | uint64(b[6])<<8 | uint64(b[5])<<16 | uint64(b[4])<<24 |
		uint64(b[3])<<32 | uint64(b[2])<<40 | uint64(b[1])<<48 | uint64(b[0])<<56
}

func nativeU32(b []byte) uint32 {
	_ = b[3]
	const isLittle = ^uint8(0x01)&0x01 == 0
	if isLittle {
		return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
	}
	return uint32(b[3]) | uint32(b[2])<<8 | uint32(b[1])<<16 | uint32(b[0])<<24
}

// EthtoolCoalesce represents the fields of struct ethtool_coalesce that matter
// for latency analysis. The full struct is cmd(4) + 22*u32 = 92 bytes; we
// decode only the interrupt-coalescing fields that add receive latency.
type EthtoolCoalesce struct {
	Supported       bool
	RxUsecs         uint32 // rx-usecs: delay before an RX interrupt
	RxMaxFrames     uint32 // rx-frames: frames before an RX interrupt
	RxUseAdaptive   bool   // adaptive-rx: driver tunes RX coalescing
	TxUsecs         uint32
	TxMaxFrames     uint32
	TxUseAdaptive   bool
}

// ParseEthtoolCoalesce decodes the 92-byte struct ethtool_coalesce returned by
// ETHTOOL_GCOALESCE. Layout (all fields u32, native order):
//
//	 0: cmd
//	 4: rx_coalesce_usecs
//	 8: rx_max_coalesced_frames
//	12: rx_coalesce_usecs_irq
//	16: rx_max_coalesced_frames_irq
//	20: tx_coalesce_usecs
//	24: tx_max_coalesced_frames
//	28: tx_coalesce_usecs_irq
//	32: tx_max_coalesced_frames_irq
//	36: stats_block_coalesce_usecs
//	40: use_adaptive_rx_coalesce
//	44: use_adaptive_tx_coalesce
//	48: pkt_rate_low
//	... (rest not needed)
func ParseEthtoolCoalesce(buf []byte) (EthtoolCoalesce, bool) {
	if len(buf) < 92 {
		return EthtoolCoalesce{}, false
	}
	return EthtoolCoalesce{
		Supported:     true,
		RxUsecs:       nativeU32(buf[4:8]),
		RxMaxFrames:   nativeU32(buf[8:12]),
		TxUsecs:       nativeU32(buf[20:24]),
		TxMaxFrames:   nativeU32(buf[24:28]),
		RxUseAdaptive: nativeU32(buf[40:44]) != 0,
		TxUseAdaptive: nativeU32(buf[44:48]) != 0,
	}, true
}

// IfaceInfo pairs an interface name with its index, used by callers that need
// both (e.g. coalesce queries need the name for the ioctl, roles need ifindex
// for the socket).
type IfaceInfo struct {
	Name    string
	Ifindex int
}
