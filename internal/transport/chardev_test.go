package transport

import "testing"

func TestCharDevCloseIdempotent(t *testing.T) {
	var c CharDev
	if err := c.Close(); err != nil {
		t.Fatalf("Close on zero value: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close on zero value: %v", err)
	}
	var cp *CharDev
	if err := cp.Close(); err != nil {
		t.Fatalf("Close on nil pointer: %v", err)
	}
}

func TestCharDevHeaderEncoding(t *testing.T) {
	addr := Addr{
		Ifindex: 7,
		MAC:     [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
	}
	const payloadLen = 42

	var hdr [chardevHeaderLen]byte
	encodeChardevHeader(hdr[:], addr, payloadLen)

	// ifindex 7 LE
	if hdr[0] != 7 || hdr[1] != 0 || hdr[2] != 0 || hdr[3] != 0 {
		t.Fatalf("ifindex bytes: %x", hdr[0:4])
	}
	// MAC
	want := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	var got [6]byte
	copy(got[:], hdr[4:10])
	if got != want {
		t.Fatalf("MAC=%x want %x", got, want)
	}
	// payload length 42 LE
	if hdr[10] != 42 || hdr[11] != 0 {
		t.Fatalf("payload len bytes: %x", hdr[10:12])
	}

	decoded, pLen, ok := decodeChardevHeader(hdr[:])
	if !ok {
		t.Fatal("decodeChardevHeader returned !ok")
	}
	if decoded.Ifindex != addr.Ifindex {
		t.Fatalf("ifindex=%d want %d", decoded.Ifindex, addr.Ifindex)
	}
	if decoded.MAC != addr.MAC {
		t.Fatalf("MAC=%x want %x", decoded.MAC, addr.MAC)
	}
	if pLen != payloadLen {
		t.Fatalf("payloadLen=%d want %d", pLen, payloadLen)
	}
}

func TestCharDevHeaderDecodeTooShort(t *testing.T) {
	if _, _, ok := decodeChardevHeader(make([]byte, chardevHeaderLen-1)); ok {
		t.Fatal("decodeChardevHeader accepted a short buffer")
	}
}

func TestCharDevHeaderRoundTrip(t *testing.T) {
	addr := Addr{
		Ifindex: 0x01020304,
		MAC:     [6]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
	}
	const payloadLen = 1500

	var hdr [chardevHeaderLen]byte
	encodeChardevHeader(hdr[:], addr, payloadLen)

	decoded, pLen, ok := decodeChardevHeader(hdr[:])
	if !ok {
		t.Fatal("round-trip decode failed")
	}
	if decoded != addr {
		t.Fatalf("addr mismatch: got %+v want %+v", decoded, addr)
	}
	if pLen != payloadLen {
		t.Fatalf("payloadLen=%d want %d", pLen, payloadLen)
	}
}

func BenchmarkCharDevHeaderEncode(b *testing.B) {
	b.ReportAllocs()
	addr := Addr{
		Ifindex: 3,
		MAC:     [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
	}
	var hdr [chardevHeaderLen]byte
	for b.Loop() {
		encodeChardevHeader(hdr[:], addr, 256)
	}
}

func BenchmarkCharDevHeaderDecode(b *testing.B) {
	b.ReportAllocs()
	var hdr [chardevHeaderLen]byte
	encodeChardevHeader(hdr[:], Addr{Ifindex: 3, MAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}}, 256)
	for b.Loop() {
		decodeChardevHeader(hdr[:])
	}
}
