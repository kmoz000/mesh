// Package steering builds 802.11v BSS Transition Management (BTM) commands
// for client steering via hostapd's BSS_TM_REQ control-socket verb. It owns
// the command encoding and operating-class / PHY-type lookup tables; the
// decision of whom to steer and where belongs in the controller.
package steering

import (
	"errors"
	"strconv"
)

// ErrUnsupported is returned on platforms that lack the hostapd control path.
var ErrUnsupported = errors.New("steering: unsupported platform")

// Target describes one candidate BSS the client should consider roaming to.
// The fields map 1-to-1 to the 802.11k Neighbor Report element that hostapd's
// BSS_TM_REQ neighbor= parameter encodes.
type Target struct {
	BSSID      [6]byte
	OperClass  uint8
	Channel    uint8
	PhyType    uint8
	BSSIDInfo  uint32
	Preference uint8
}

// Request describes a single BSS Transition Management request to be issued
// via hostapd. Targets may be empty (the spec allows a "you should leave"
// frame with no suggestion).
type Request struct {
	StaMAC        [6]byte
	Targets       []Target
	DisassocTimer int  // 0 means omit
	Preferred     bool // sets pref=1
	Abridged      bool // sets abridged=1
	ValidInterval int  // 0 means omit
}

// Command builds the hostapd BSS_TM_REQ command string ready to send to the
// control socket. Example output:
//
//	BSS_TM_REQ aa:bb:cc:dd:ee:ff neighbor=00:11:22:33:44:55,0x0000,81,6,7 pref=1
func (r Request) Command() string {
	// Pre-size: "BSS_TM_REQ " (11) + MAC (17) + generous room for params.
	buf := make([]byte, 0, 128)
	buf = append(buf, "BSS_TM_REQ "...)
	buf = appendMAC(buf, r.StaMAC)

	for i := range r.Targets {
		t := &r.Targets[i]
		buf = append(buf, " neighbor="...)
		buf = appendMAC(buf, t.BSSID)
		if t.BSSIDInfo == 0 {
			buf = append(buf, ",0x0000,"...)
		} else {
			buf = append(buf, ",0x"...)
			buf = strconv.AppendUint(buf, uint64(t.BSSIDInfo), 16)
			buf = append(buf, ',')
		}
		buf = appendUint8(buf, t.OperClass)
		buf = append(buf, ',')
		buf = appendUint8(buf, t.Channel)
		buf = append(buf, ',')
		buf = appendUint8(buf, t.PhyType)
		if t.Preference != 0 {
			buf = append(buf, ",0301"...)
			buf = append(buf, hexLow[t.Preference>>4], hexLow[t.Preference&15])
		}
	}

	if r.Preferred {
		buf = append(buf, " pref=1"...)
	}
	if r.DisassocTimer > 0 {
		buf = append(buf, " disassoc_timer="...)
		buf = appendInt(buf, r.DisassocTimer)
	}
	if r.Abridged {
		buf = append(buf, " abridged=1"...)
	}
	if r.ValidInterval > 0 {
		buf = append(buf, " valid_int="...)
		buf = appendInt(buf, r.ValidInterval)
	}
	return string(buf)
}

// OperatingClass returns the IEEE 802.11 global operating class for the given
// band and channel width. band: 1=2.4 GHz, 2=5 GHz, 3=6 GHz. widthMHz is
// the channel width in MHz (20/40/80/160/320). Returns 0 for unknown input.
func OperatingClass(band uint8, widthMHz uint16) uint8 {
	switch band {
	case 1: // 2.4 GHz
		return 81
	case 2: // 5 GHz
		if widthMHz >= 80 {
			return 128
		}
		return 115 // ≤40 MHz lower 5 GHz default
	case 3: // 6 GHz
		switch widthMHz {
		case 40:
			return 132
		case 80:
			return 133
		case 160:
			return 134
		case 320:
			return 137
		default:
			return 131 // 20 MHz default
		}
	}
	return 0
}

// OperatingClass5Upper returns 121 for 5 GHz upper channels (>100). Call this
// when the channel is known and ≤40 MHz width; OperatingClass returns 115
// (lower) as a simplified default.
func OperatingClass5Upper() uint8 { return 121 }

// PhyType returns the 802.11 PHY type for the given band and channel width.
// band: 1=2.4 GHz, 2=5 GHz, 3=6 GHz. Safe defaults: HT(7), VHT(9), HE(14),
// EHT(15).
func PhyType(band uint8, widthMHz uint16) uint8 {
	switch band {
	case 1:
		return 7 // HT
	case 2:
		if widthMHz >= 160 {
			return 14 // HE
		}
		return 9 // VHT
	case 3:
		return 15 // EHT
	}
	return 7 // safe fallback
}

// MACString formats a 6-byte MAC as colon-separated lowercase hex.
func MACString(mac [6]byte) string {
	var buf [17]byte
	hexEncode(buf[0:2], mac[0])
	buf[2] = ':'
	hexEncode(buf[3:5], mac[1])
	buf[5] = ':'
	hexEncode(buf[6:8], mac[2])
	buf[8] = ':'
	hexEncode(buf[9:11], mac[3])
	buf[11] = ':'
	hexEncode(buf[12:14], mac[4])
	buf[14] = ':'
	hexEncode(buf[15:17], mac[5])
	return string(buf[:])
}

// hexLow is the lowercase hex digit table.
const hexLow = "0123456789abcdef"

// hexEncode writes the two lowercase hex digits of b into dst[0:2].
func hexEncode(dst []byte, b byte) {
	dst[0] = hexLow[b>>4]
	dst[1] = hexLow[b&0x0f]
}

// appendMAC appends a colon-separated lowercase MAC to dst.
func appendMAC(dst []byte, mac [6]byte) []byte {
	dst = append(dst, hexLow[mac[0]>>4], hexLow[mac[0]&0x0f], ':')
	dst = append(dst, hexLow[mac[1]>>4], hexLow[mac[1]&0x0f], ':')
	dst = append(dst, hexLow[mac[2]>>4], hexLow[mac[2]&0x0f], ':')
	dst = append(dst, hexLow[mac[3]>>4], hexLow[mac[3]&0x0f], ':')
	dst = append(dst, hexLow[mac[4]>>4], hexLow[mac[4]&0x0f], ':')
	dst = append(dst, hexLow[mac[5]>>4], hexLow[mac[5]&0x0f])
	return dst
}

// appendUint8 appends the decimal representation of v to dst without
// allocation (no strconv).
func appendUint8(dst []byte, v uint8) []byte {
	if v >= 100 {
		dst = append(dst, byte('0'+v/100))
		v %= 100
		dst = append(dst, byte('0'+v/10))
		dst = append(dst, byte('0'+v%10))
		return dst
	}
	if v >= 10 {
		dst = append(dst, byte('0'+v/10))
		dst = append(dst, byte('0'+v%10))
		return dst
	}
	dst = append(dst, byte('0'+v))
	return dst
}

// appendInt appends a non-negative decimal integer to dst.
func appendInt(dst []byte, n int) []byte {
	if n == 0 {
		return append(dst, '0')
	}
	// Largest int we need is small (timer values), so a small stack is fine.
	var tmp [20]byte
	i := len(tmp)
	for n > 0 {
		i--
		tmp[i] = byte('0' + n%10)
		n /= 10
	}
	return append(dst, tmp[i:]...)
}
