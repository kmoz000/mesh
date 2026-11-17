package vendorie

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// docVector is the hex string from docs/custom-kernel-stack.md §8.3:
//
//	dd1103574d0101010000000000000000010000
//
// It encodes: controller role, zero network ID, no capabilities.
var docVector = []byte{
	0xdd, 0x11,
	0x03, 0x57, 0x4d,
	0x01,
	0x01, 0x01,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x01, 0x00,
	0x00,
}

func TestBuildDocVector(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if !bytes.Equal(ie, docVector) {
		t.Fatalf("Build mismatch\n got %x\nwant %x", ie, docVector)
	}
}

func TestBuildSize(t *testing.T) {
	ie := Build(RoleAgent, [8]byte{}, Capabilities{})
	if len(ie) != Size {
		t.Fatalf("got len %d, want %d", len(ie), Size)
	}
}

func TestBuildTag(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[0] != Tag {
		t.Fatalf("tag = %#x, want %#x", ie[0], Tag)
	}
}

func TestBuildLength(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[1] != dataLen {
		t.Fatalf("length = %d, want %d", ie[1], dataLen)
	}
}

func TestBuildOUI(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[2] != 0x03 || ie[3] != 0x57 || ie[4] != 0x4D {
		t.Fatalf("OUI = %02x:%02x:%02x, want 03:57:4D", ie[2], ie[3], ie[4])
	}
}

func TestBuildOUIType(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[5] != OUIType {
		t.Fatalf("OUI type = %#x, want %#x", ie[5], OUIType)
	}
}

func TestBuildVersion(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[6] != Version {
		t.Fatalf("version = %#x, want %#x", ie[6], Version)
	}
}

func TestBuildRoleController(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[7] != RoleController {
		t.Fatalf("role = %#x, want %#x", ie[7], RoleController)
	}
}

func TestBuildRoleAgent(t *testing.T) {
	ie := Build(RoleAgent, [8]byte{}, Capabilities{})
	if ie[7] != RoleAgent {
		t.Fatalf("role = %#x, want %#x", ie[7], RoleAgent)
	}
}

func TestBuildNetworkID(t *testing.T) {
	nid := [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0x11, 0x22, 0x33, 0x44}
	ie := Build(RoleAgent, nid, Capabilities{})
	var got [8]byte
	copy(got[:], ie[8:16])
	if got != nid {
		t.Fatalf("networkID = %x, want %x", got, nid)
	}
}

func TestBuildProtocolVersion(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	pv := binary.LittleEndian.Uint16(ie[16:18])
	if pv != ProtocolVersion {
		t.Fatalf("protocol version = %d, want %d", pv, ProtocolVersion)
	}
}

func TestBuildCapsNone(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	if ie[18] != 0 {
		t.Fatalf("caps = %#x, want 0x00", ie[18])
	}
}

func TestBuildCapsBackhaul(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{Backhaul: true})
	if ie[18] != CapBackhaul {
		t.Fatalf("caps = %#x, want %#x", ie[18], CapBackhaul)
	}
}

func TestBuildCapsMLO(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{MLO: true})
	if ie[18] != CapMLO {
		t.Fatalf("caps = %#x, want %#x", ie[18], CapMLO)
	}
}

func TestBuildCapsSixGHz(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{SixGHz: true})
	if ie[18] != CapSixGHz {
		t.Fatalf("caps = %#x, want %#x", ie[18], CapSixGHz)
	}
}

func TestBuildCapsAll(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{Backhaul: true, MLO: true, SixGHz: true})
	want := byte(CapBackhaul | CapMLO | CapSixGHz)
	if ie[18] != want {
		t.Fatalf("caps = %#x, want %#x", ie[18], want)
	}
}

func TestBuildCapsCombinations(t *testing.T) {
	tests := []struct {
		name string
		caps Capabilities
		want byte
	}{
		{"backhaul+mlo", Capabilities{Backhaul: true, MLO: true}, CapBackhaul | CapMLO},
		{"backhaul+6ghz", Capabilities{Backhaul: true, SixGHz: true}, CapBackhaul | CapSixGHz},
		{"mlo+6ghz", Capabilities{MLO: true, SixGHz: true}, CapMLO | CapSixGHz},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ie := Build(RoleController, [8]byte{}, tt.caps)
			if ie[18] != tt.want {
				t.Fatalf("caps = %#x, want %#x", ie[18], tt.want)
			}
		})
	}
}

func TestHexDocVector(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	got := Hex(ie)
	want := "dd1103574d0101010000000000000000010000"
	if got != want {
		t.Fatalf("Hex =\n %s\nwant %s", got, want)
	}
}

func TestHexEmpty(t *testing.T) {
	if got := Hex(nil); got != "" {
		t.Fatalf("Hex(nil) = %q, want empty", got)
	}
	if got := Hex([]byte{}); got != "" {
		t.Fatalf("Hex([]) = %q, want empty", got)
	}
}

func TestHexLowercase(t *testing.T) {
	ie := Build(RoleAgent, [8]byte{0xFF, 0xAB, 0xCD, 0xEF, 0x01, 0x23, 0x45, 0x67}, Capabilities{Backhaul: true, MLO: true, SixGHz: true})
	hex := Hex(ie)
	for i, c := range hex {
		if c >= 'A' && c <= 'F' {
			t.Fatalf("uppercase at index %d: %c", i, c)
		}
	}
}

func TestParseRoundTrip(t *testing.T) {
	nid := [8]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	caps := Capabilities{Backhaul: true, MLO: true, SixGHz: true}
	ie := Build(RoleAgent, nid, caps)
	role, gotNID, gotCaps, ok := Parse(ie)
	if !ok {
		t.Fatal("Parse returned ok=false")
	}
	if role != RoleAgent {
		t.Fatalf("role = %#x, want %#x", role, RoleAgent)
	}
	if gotNID != nid {
		t.Fatalf("networkID = %x, want %x", gotNID, nid)
	}
	if gotCaps != caps {
		t.Fatalf("caps = %+v, want %+v", gotCaps, caps)
	}
}

func TestParseRoundTripController(t *testing.T) {
	nid := [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF, 0x11, 0x22}
	caps := Capabilities{Backhaul: true}
	ie := Build(RoleController, nid, caps)
	role, gotNID, gotCaps, ok := Parse(ie)
	if !ok {
		t.Fatal("Parse returned ok=false")
	}
	if role != RoleController {
		t.Fatalf("role = %#x, want %#x", role, RoleController)
	}
	if gotNID != nid {
		t.Fatalf("networkID = %x, want %x", gotNID, nid)
	}
	if gotCaps != caps {
		t.Fatalf("caps = %+v, want %+v", gotCaps, caps)
	}
}

func TestParseWrongOUI(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	ie[2] = 0xFF // corrupt first OUI byte
	_, _, _, ok := Parse(ie)
	if ok {
		t.Fatal("Parse accepted wrong OUI")
	}
}

func TestParseWrongType(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	ie[5] = 0x99 // corrupt OUI type
	_, _, _, ok := Parse(ie)
	if ok {
		t.Fatal("Parse accepted wrong OUI type")
	}
}

func TestParseWrongVersion(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	ie[6] = 0x99 // corrupt version
	_, _, _, ok := Parse(ie)
	if ok {
		t.Fatal("Parse accepted wrong version")
	}
}

func TestParseShortBuffer(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	for n := 0; n < Size; n++ {
		_, _, _, ok := Parse(ie[:n])
		if ok {
			t.Fatalf("Parse accepted %d-byte buffer", n)
		}
	}
}

func TestParseNil(t *testing.T) {
	_, _, _, ok := Parse(nil)
	if ok {
		t.Fatal("Parse accepted nil")
	}
}

func TestParseWrongTag(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	ie[0] = 0x00 // wrong tag
	_, _, _, ok := Parse(ie)
	if ok {
		t.Fatal("Parse accepted wrong tag")
	}
}

func TestParseWrongLength(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	ie[1] = 0xFF // wrong length field
	_, _, _, ok := Parse(ie)
	if ok {
		t.Fatal("Parse accepted wrong length field")
	}
}

func TestParseTrailingBytes(t *testing.T) {
	ie := Build(RoleController, [8]byte{}, Capabilities{})
	// Append extra bytes; Parse should still succeed.
	ie = append(ie, 0x00, 0x00, 0x00)
	_, _, _, ok := Parse(ie)
	if !ok {
		t.Fatal("Parse rejected IE with trailing bytes")
	}
}

// --- benchmarks (paper hot-path numbers) ---

func BenchmarkBuild(b *testing.B) {
	b.ReportAllocs()
	nid := [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0x11, 0x22, 0x33, 0x44}
	caps := Capabilities{Backhaul: true, MLO: true, SixGHz: true}
	for b.Loop() {
		Build(RoleController, nid, caps)
	}
}

func BenchmarkHex(b *testing.B) {
	b.ReportAllocs()
	ie := Build(RoleAgent, [8]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08},
		Capabilities{Backhaul: true, MLO: true})
	for b.Loop() {
		Hex(ie)
	}
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	ie := Build(RoleAgent, [8]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08},
		Capabilities{Backhaul: true, MLO: true, SixGHz: true})
	for b.Loop() {
		Parse(ie)
	}
}

func BenchmarkBuildHex(b *testing.B) {
	b.ReportAllocs()
	nid := [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0x11, 0x22, 0x33, 0x44}
	caps := Capabilities{Backhaul: true, MLO: true, SixGHz: true}
	for b.Loop() {
		Hex(Build(RoleController, nid, caps))
	}
}
