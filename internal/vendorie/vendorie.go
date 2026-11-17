// Package vendorie builds and parses the WantasticMesh vendor-specific
// Information Element injected into AP beacons. The IE format follows
// docs/custom-kernel-stack.md §8.2.
//
// The package is a leaf: it imports nothing outside the standard library and
// has no transport dependency.
package vendorie

import (
	"encoding/binary"
	"errors"
	"time"
)

const (
	// Tag is the IEEE 802.11 Vendor Specific IE tag number.
	Tag = 0xDD

	// OUI bytes (locally-administered, matching mesh multicast MAC bytes 1-3).
	oui0 = 0x03
	oui1 = 0x57
	oui2 = 0x4D

	// OUIType identifies the IE as a WantasticMesh IE within the OUI space.
	OUIType = 0x01

	// Version is the IE data format version.
	Version = 0x01

	// RoleController identifies a controller node.
	RoleController = 0x01
	// RoleAgent identifies an agent node.
	RoleAgent = 0x02

	// ProtocolVersion is the mesh protocol version written into the IE.
	// Matches statusSchema=1 from the status-json work.
	ProtocolVersion uint16 = 1

	// Size is the total IE byte count: tag(1) + length(1) + OUI(3) + type(1) + data(13) = 19.
	Size = 19

	// dataLen is the value written into the length field: OUI(3) + type(1) + data(13) = 17.
	dataLen = Size - 2

	// Capability bits.
	CapBackhaul = 1 << 0
	CapMLO      = 1 << 1
	CapSixGHz   = 1 << 2
)

var (
	// ErrUnsupported is returned by Inject/Clear on platforms without hostapd.
	ErrUnsupported = errors.New("vendorie: unsupported platform")
)

// Commander is the interface needed to issue hostapd control commands.
// *hostapd.Conn satisfies this.
type Commander interface {
	RequestOK(cmd string, timeout time.Duration) error
}

// Capabilities describes the feature bits carried in the IE.
type Capabilities struct {
	Backhaul bool
	MLO      bool
	SixGHz   bool
}

func capsToField(c Capabilities) byte {
	var b byte
	if c.Backhaul {
		b |= CapBackhaul
	}
	if c.MLO {
		b |= CapMLO
	}
	if c.SixGHz {
		b |= CapSixGHz
	}
	return b
}

func fieldToCaps(b byte) Capabilities {
	return Capabilities{
		Backhaul: b&CapBackhaul != 0,
		MLO:      b&CapMLO != 0,
		SixGHz:   b&CapSixGHz != 0,
	}
}

// Build returns the full IE TLV (tag + length + OUI + type + data).
// The returned slice is 19 bytes long.
func Build(role byte, networkID [8]byte, caps Capabilities) []byte {
	var buf [Size]byte
	buf[0] = Tag
	buf[1] = dataLen
	buf[2] = oui0
	buf[3] = oui1
	buf[4] = oui2
	buf[5] = OUIType
	buf[6] = Version
	buf[7] = role
	copy(buf[8:16], networkID[:])
	binary.LittleEndian.PutUint16(buf[16:18], ProtocolVersion)
	buf[18] = capsToField(caps)
	return buf[:]
}

// hexDigit is a lookup table for lowercase hex encoding.
const hexDigit = "0123456789abcdef"

// Hex returns the lowercase hex encoding of ie. hostapd's vendor_elements
// setting expects this format. No fmt.Sprintf on the hot path.
func Hex(ie []byte) string {
	n := len(ie)
	if n == 0 {
		return ""
	}
	// For typical IE sizes (<=19 bytes), use a stack-allocated buffer.
	if n <= Size {
		var buf [2 * Size]byte
		for i, b := range ie {
			buf[2*i] = hexDigit[b>>4]
			buf[2*i+1] = hexDigit[b&0x0f]
		}
		return string(buf[:2*n])
	}
	out := make([]byte, 2*n)
	for i, b := range ie {
		out[2*i] = hexDigit[b>>4]
		out[2*i+1] = hexDigit[b&0x0f]
	}
	return string(out)
}

// Parse decodes a received vendor IE back into its fields. It returns
// ok=false if the OUI, type, or version do not match, or if the buffer
// is too short. Trailing bytes beyond Size are tolerated.
func Parse(ie []byte) (role byte, networkID [8]byte, caps Capabilities, ok bool) {
	if len(ie) < 2 {
		return
	}
	if ie[0] != Tag || ie[1] != dataLen {
		return
	}
	if len(ie) < Size {
		return
	}
	if ie[2] != oui0 || ie[3] != oui1 || ie[4] != oui2 {
		return
	}
	if ie[5] != OUIType {
		return
	}
	if ie[6] != Version {
		return
	}
	role = ie[7]
	copy(networkID[:], ie[8:16])
	// protocol version at [16:18] LE — ignore for now (forward compat)
	caps = fieldToCaps(ie[18])
	ok = true
	return
}
