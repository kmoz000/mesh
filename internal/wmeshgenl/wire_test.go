package wmeshgenl

import (
	"encoding/binary"
	"errors"
	"testing"
)

func nestedAttr(typ uint16, attrs ...attribute) attribute {
	var b [256]byte
	off := 0
	for _, a := range attrs {
		length := attrHeaderLen + len(a.data)
		binary.NativeEndian.PutUint16(b[off:], uint16(length))
		binary.NativeEndian.PutUint16(b[off+2:], a.typ)
		copy(b[off+4:], a.data)
		off += align4(length)
	}
	return attribute{typ: typ | 0x8000, data: append([]byte(nil), b[:off]...)}
}

func encodedAttrs(t *testing.T, attrs ...attribute) []byte {
	t.Helper()
	var b [512]byte
	m, err := buildRequest(b[:], 42, nlmFRequest, 7, 9, 1, 0, attrs...)
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), m[nlHeaderLen+genlHeaderLen:]...)
}

func TestBuildRequestRoundTrip(t *testing.T) {
	var b [256]byte
	m, err := buildRequest(b[:], 42, nlmFRequest|nlmFAck, 11, 12, CmdFrameTX, 1,
		u32attr(AttrIfindex, 9),
		attribute{typ: AttrMAC, data: []byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}},
		u16attr(AttrFrameLen, 100))
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.NativeEndian.Uint32(m[:4]); int(got) != len(m) {
		t.Fatalf("length=%d want %d", got, len(m))
	}
	if m[16] != CmdFrameTX {
		t.Fatalf("cmd=%d want %d", m[16], CmdFrameTX)
	}
	seen := map[uint16]bool{}
	if err := walkAttrs(m[20:], func(typ uint16, _ []byte) error { seen[typ] = true; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []uint16{AttrIfindex, AttrMAC, AttrFrameLen} {
		if !seen[typ] {
			t.Fatalf("attribute %d missing", typ)
		}
	}
}

func TestBuildRequestOverflow(t *testing.T) {
	var tiny [8]byte
	_, err := buildRequest(tiny[:], 42, 0, 1, 1, 1, 0, u32attr(1, 1))
	if !errors.Is(err, ErrOverflow) {
		t.Fatalf("expected ErrOverflow, got %v", err)
	}
}

func TestWalkAttrsU32(t *testing.T) {
	attrs := encodedAttrs(t, u32attr(AttrIfindex, 42))
	var got uint32
	if err := walkAttrs(attrs, func(typ uint16, p []byte) error {
		if typ == AttrIfindex && len(p) >= 4 {
			got = binary.NativeEndian.Uint32(p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got != 42 {
		t.Fatalf("ifindex=%d want 42", got)
	}
}

func TestFindAttr(t *testing.T) {
	attrs := encodedAttrs(t,
		u32attr(AttrIfindex, 7),
		u8attr(AttrEventType, 2))
	p, ok, err := findAttr(attrs, AttrEventType)
	if err != nil || !ok {
		t.Fatalf("findAttr ok=%v err=%v", ok, err)
	}
	if len(p) < 1 || p[0] != 2 {
		t.Fatalf("event_type=%v want [2]", p)
	}
	_, ok, err = findAttr(attrs, AttrFrame)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("found AttrFrame in attrs that don't contain it")
	}
}

func TestParseMcastGroups(t *testing.T) {
	grp1 := nestedAttr(1,
		stringAttr(ctrlAttrMcastGrpName, "events"),
		u32attr(ctrlAttrMcastGrpID, 42))
	grp2 := nestedAttr(2,
		stringAttr(ctrlAttrMcastGrpName, "config"),
		u32attr(ctrlAttrMcastGrpID, 43))
	outer := nestedAttr(ctrlAttrMcastGroups, grp1, grp2)
	groups, err := parseMcastGroups(outer.data)
	if err != nil {
		t.Fatalf("parseMcastGroups: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2", len(groups))
	}
	if groups[0].name != "events" || groups[0].id != 42 {
		t.Fatalf("group[0] name=%q id=%d", groups[0].name, groups[0].id)
	}
	if groups[1].name != "config" || groups[1].id != 43 {
		t.Fatalf("group[1] name=%q id=%d", groups[1].name, groups[1].id)
	}
}

func TestParseMcastGroupsEmpty(t *testing.T) {
	groups, err := parseMcastGroups(nil)
	if err != nil {
		t.Fatalf("parseMcastGroups(nil): %v", err)
	}
	if len(groups) != 0 {
		t.Fatalf("got %d groups from nil, want 0", len(groups))
	}
}

func TestParseEvent(t *testing.T) {
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	payload := []byte{0x01, 0x02, 0x03, 0x04}
	attrs := encodedAttrs(t,
		u32attr(AttrIfindex, 42),
		attribute{typ: AttrMAC, data: mac[:]},
		attribute{typ: AttrFrame, data: payload})
	ev := parseEvent(CmdFrameRX, attrs)
	if ev.Cmd != CmdFrameRX {
		t.Fatalf("Cmd=%d want %d", ev.Cmd, CmdFrameRX)
	}
	if ev.Ifindex != 42 {
		t.Fatalf("Ifindex=%d want 42", ev.Ifindex)
	}
	if ev.MAC != mac {
		t.Fatalf("MAC=%x want %x", ev.MAC, mac)
	}
	if len(ev.Frame) != 4 || ev.Frame[0] != 1 {
		t.Fatalf("Frame=%x want 01020304", ev.Frame)
	}
}

func TestParseEventIfaceEvent(t *testing.T) {
	attrs := encodedAttrs(t,
		u32attr(AttrIfindex, 7),
		u8attr(AttrEventType, EvIfDown))
	ev := parseEvent(CmdIfaceEvent, attrs)
	if ev.Cmd != CmdIfaceEvent {
		t.Fatalf("Cmd=%d want %d", ev.Cmd, CmdIfaceEvent)
	}
	if ev.Ifindex != 7 {
		t.Fatalf("Ifindex=%d want 7", ev.Ifindex)
	}
	if ev.EvType != EvIfDown {
		t.Fatalf("EvType=%d want %d", ev.EvType, EvIfDown)
	}
}

func TestParseEventPartial(t *testing.T) {
	attrs := encodedAttrs(t, u32attr(AttrIfindex, 3))
	ev := parseEvent(CmdGetTopo, attrs)
	if ev.Cmd != CmdGetTopo || ev.Ifindex != 3 {
		t.Fatalf("partial event: %+v", ev)
	}
	if ev.MAC != ([6]byte{}) || ev.Frame != nil || ev.EvType != 0 {
		t.Fatalf("unexpected fields in partial event: %+v", ev)
	}
}

func TestMalformedInputRejected(t *testing.T) {
	if err := walkAttrs([]byte{3, 0, 1, 0}, func(uint16, []byte) error { return nil }); !errors.Is(err, ErrMalformed) {
		t.Fatalf("walkAttrs error=%v", err)
	}
	bad := make([]byte, nlHeaderLen)
	binary.NativeEndian.PutUint32(bad[:4], uint32(nlHeaderLen+4))
	if err := parseMessages(bad, func(message) error { return nil }); !errors.Is(err, ErrMalformed) {
		t.Fatalf("parseMessages error=%v", err)
	}
}

func TestParseMessagesShort(t *testing.T) {
	if err := parseMessages([]byte{1, 2, 3}, func(message) error { return nil }); !errors.Is(err, ErrShort) {
		t.Fatalf("expected ErrShort, got %v", err)
	}
}

// --- benchmarks ---

func BenchmarkParseEvent(b *testing.B) {
	b.ReportAllocs()
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	var raw [512]byte
	attrs := []attribute{
		u32attr(AttrIfindex, 42),
		{typ: AttrMAC, data: mac[:]},
		{typ: AttrFrame, data: []byte{1, 2, 3, 4, 5, 6, 7, 8}},
	}
	m, err := buildRequest(raw[:], 42, nlmFRequest, 7, 9, 1, 0, attrs...)
	if err != nil {
		b.Fatal(err)
	}
	encoded := append([]byte(nil), m[nlHeaderLen+genlHeaderLen:]...)
	for b.Loop() {
		parseEvent(CmdFrameRX, encoded)
	}
}

func BenchmarkBuildRequest(b *testing.B) {
	b.ReportAllocs()
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	payload := make([]byte, 64)
	var buf [512]byte
	for b.Loop() {
		buildRequest(buf[:], 42, nlmFRequest|nlmFAck, 1, 1, CmdFrameTX, 1,
			u32attr(AttrIfindex, 9),
			attribute{typ: AttrMAC, data: mac[:]},
			attribute{typ: AttrFrame, data: payload},
			u16attr(AttrFrameLen, uint16(len(payload))))
	}
}

func BenchmarkParseMcastGroups(b *testing.B) {
	b.ReportAllocs()
	grp1 := nestedAttr(1,
		stringAttr(ctrlAttrMcastGrpName, "events"),
		u32attr(ctrlAttrMcastGrpID, 42))
	grp2 := nestedAttr(2,
		stringAttr(ctrlAttrMcastGrpName, "config"),
		u32attr(ctrlAttrMcastGrpID, 43))
	outer := nestedAttr(ctrlAttrMcastGroups, grp1, grp2)
	for b.Loop() {
		parseMcastGroups(outer.data)
	}
}
