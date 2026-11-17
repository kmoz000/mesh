package transport

import (
	"encoding/binary"
	"testing"
	"time"
)

func putNativeU32(b []byte, v uint32) { binary.NativeEndian.PutUint32(b, v) }
func putNativeU64(b []byte, v uint64) { binary.NativeEndian.PutUint64(b, v) }

func TestParseTimestampNS(t *testing.T) {
	// Build a single SCM_TIMESTAMPNS cmsg: hdr(16) + timespec(16) = 32 bytes.
	const (
		solSocket      int32 = 1
		scmTimestampNS int32 = 35
	)
	var buf [32]byte
	putNativeU64(buf[0:8], 32)                       // cmsg_len = header + data
	putNativeU32(buf[8:12], uint32(solSocket))       // cmsg_level
	putNativeU32(buf[12:16], uint32(scmTimestampNS)) // cmsg_type
	putNativeU64(buf[16:24], 1700000000)             // tv_sec
	putNativeU64(buf[24:32], 123456789)              // tv_nsec

	got, ok := ParseTimestampNS(buf[:], solSocket, scmTimestampNS)
	if !ok {
		t.Fatal("ParseTimestampNS returned !ok on a valid cmsg")
	}
	want := time.Unix(1700000000, 123456789)
	if !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseTimestampNSWrongType(t *testing.T) {
	var buf [32]byte
	putNativeU64(buf[0:8], 32)
	putNativeU32(buf[8:12], 1)   // SOL_SOCKET
	putNativeU32(buf[12:16], 99) // wrong type
	putNativeU64(buf[16:24], 1700000000)
	putNativeU64(buf[24:32], 0)

	if _, ok := ParseTimestampNS(buf[:], 1, 35); ok {
		t.Fatal("should not match wrong cmsg type")
	}
}

func TestParseTimestampNSEmpty(t *testing.T) {
	if _, ok := ParseTimestampNS(nil, 1, 35); ok {
		t.Fatal("should return false on nil buffer")
	}
	if _, ok := ParseTimestampNS([]byte{}, 1, 35); ok {
		t.Fatal("should return false on empty buffer")
	}
}

func TestParseEthtoolCoalesce(t *testing.T) {
	var buf [92]byte
	putNativeU32(buf[0:4], 0x0e)  // ETHTOOL_GCOALESCE
	putNativeU32(buf[4:8], 100)   // rx_coalesce_usecs
	putNativeU32(buf[8:12], 64)   // rx_max_coalesced_frames
	putNativeU32(buf[20:24], 200) // tx_coalesce_usecs
	putNativeU32(buf[24:28], 128) // tx_max_coalesced_frames
	putNativeU32(buf[40:44], 1)   // use_adaptive_rx
	putNativeU32(buf[44:48], 0)   // use_adaptive_tx

	c, ok := ParseEthtoolCoalesce(buf[:])
	if !ok {
		t.Fatal("ParseEthtoolCoalesce returned !ok")
	}
	if c.RxUsecs != 100 || c.RxMaxFrames != 64 || !c.RxUseAdaptive {
		t.Fatalf("RX: usecs=%d frames=%d adaptive=%v", c.RxUsecs, c.RxMaxFrames, c.RxUseAdaptive)
	}
	if c.TxUsecs != 200 || c.TxMaxFrames != 128 || c.TxUseAdaptive {
		t.Fatalf("TX: usecs=%d frames=%d adaptive=%v", c.TxUsecs, c.TxMaxFrames, c.TxUseAdaptive)
	}
}

func TestParseEthtoolCoalesceShort(t *testing.T) {
	if _, ok := ParseEthtoolCoalesce(make([]byte, 91)); ok {
		t.Fatal("should reject short buffer")
	}
}
