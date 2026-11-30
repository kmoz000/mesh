package transport

import (
	"encoding/binary"
	"testing"
	"time"
)

func putNativeU32(b []byte, v uint32) { binary.NativeEndian.PutUint32(b, v) }
func putTestLong(b []byte, v uint64) {
	if wordBytes == 4 {
		binary.NativeEndian.PutUint32(b, uint32(v))
	} else {
		binary.NativeEndian.PutUint64(b, v)
	}
}

func TestParseTimestampNS(t *testing.T) {
	var buf [cmsghdrLen + 2*wordBytes]byte
	putTestLong(buf[:], uint64(len(buf)))
	putNativeU32(buf[wordBytes:], 1)
	putNativeU32(buf[wordBytes+4:], 35)
	putTestLong(buf[cmsghdrLen:], 1700000000)
	putTestLong(buf[cmsghdrLen+wordBytes:], 123456789)
	got, ok := ParseTimestampNS(buf[:], 1, 35)
	if !ok || !got.Equal(time.Unix(1700000000, 123456789)) {
		t.Fatalf("timestamp %v, ok=%v", got, ok)
	}
	if _, ok := ParseTimestampNS(buf[:], 1, 36); ok {
		t.Fatal("accepted other control message")
	}
	last := make([]byte, cmsghdrLen+1)
	putTestLong(last, uint64(len(last)))
	if _, ok := ParseTimestampNS(last, 1, 35); ok {
		t.Fatal("accepted incomplete message")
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
