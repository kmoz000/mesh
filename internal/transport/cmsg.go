// cmsg.go — control-message and timespec parsers, pure Go, testable on any host.

package transport

import (
	"encoding/binary"
	"strconv"
	"time"
)

// Linux SCM_TIMESTAMPNS (old timespec ABI) uses two native longs.
const wordBytes = strconv.IntSize / 8
const cmsghdrLen = wordBytes + 8

func nativeLong(b []byte) int64 {
	if wordBytes == 4 {
		return int64(int32(binary.NativeEndian.Uint32(b)))
	}
	return int64(binary.NativeEndian.Uint64(b))
}

// ParseTimestampNS extracts a kernel RX timestamp from native control data.
func ParseTimestampNS(buf []byte, level, typ int32) (time.Time, bool) {
	for len(buf) >= cmsghdrLen {
		n := nativeLong(buf)
		if n < cmsghdrLen || n > int64(len(buf)) {
			break
		}
		length := int(n)
		if int32(binary.NativeEndian.Uint32(buf[wordBytes:])) == level &&
			int32(binary.NativeEndian.Uint32(buf[wordBytes+4:])) == typ &&
			length >= cmsghdrLen+2*wordBytes {
			data := buf[cmsghdrLen:length]
			sec, nsec := nativeLong(data), nativeLong(data[wordBytes:])
			if nsec >= 0 && nsec < 1e9 {
				return time.Unix(sec, nsec), true
			}
		}
		next := (length + wordBytes - 1) &^ (wordBytes - 1)
		if next < length || next > len(buf) {
			break
		}
		buf = buf[next:]
	}
	return time.Time{}, false
}

// EthtoolCoalesce represents the fields of struct ethtool_coalesce that matter
// for latency analysis. The full struct is cmd(4) + 22*u32 = 92 bytes; we
// decode only the interrupt-coalescing fields that add receive latency.
type EthtoolCoalesce struct {
	Supported     bool
	RxUsecs       uint32 // rx-usecs: delay before an RX interrupt
	RxMaxFrames   uint32 // rx-frames: frames before an RX interrupt
	RxUseAdaptive bool   // adaptive-rx: driver tunes RX coalescing
	TxUsecs       uint32
	TxMaxFrames   uint32
	TxUseAdaptive bool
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
		RxUsecs:       binary.NativeEndian.Uint32(buf[4:8]),
		RxMaxFrames:   binary.NativeEndian.Uint32(buf[8:12]),
		TxUsecs:       binary.NativeEndian.Uint32(buf[20:24]),
		TxMaxFrames:   binary.NativeEndian.Uint32(buf[24:28]),
		RxUseAdaptive: binary.NativeEndian.Uint32(buf[40:44]) != 0,
		TxUseAdaptive: binary.NativeEndian.Uint32(buf[44:48]) != 0,
	}, true
}

// IfaceInfo pairs an interface name with its index, used by callers that need
// both (e.g. coalesce queries need the name for the ioctl, roles need ifindex
// for the socket).
type IfaceInfo struct {
	Name    string
	Ifindex int
}
