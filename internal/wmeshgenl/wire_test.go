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

// TestParseMessagesMulti walks a buffer holding a genl message followed by an
// NLMSG_ERROR ack, as the kernel returns them, and checks that the header
// fields, the genl cmd byte and the body slices come back intact.
func TestParseMessagesMulti(t *testing.T) {
	var raw [512]byte
	first, err := buildRequest(raw[:], 42, nlmFRequest, 7, 9, CmdFrameRX, 1,
		u32attr(AttrIfindex, 3),
		u8attr(AttrEventType, EvIfUp))
	if err != nil {
		t.Fatal(err)
	}
	buf := append([]byte(nil), first...)

	// NLMSG_ERROR with code 0 (an ack): 16-byte header + 4-byte errno +
	// echoed 16-byte request header.
	ack := make([]byte, nlHeaderLen+4+nlHeaderLen)
	binary.NativeEndian.PutUint32(ack[0:4], uint32(len(ack)))
	binary.NativeEndian.PutUint16(ack[4:6], nlmsgError)
	binary.NativeEndian.PutUint32(ack[8:12], 7)
	binary.NativeEndian.PutUint32(ack[12:16], 9)
	binary.NativeEndian.PutUint32(ack[16:20], 0)
	buf = append(buf, ack...)

	var got []message
	if err := parseMessages(buf, func(m message) error {
		got = append(got, m)
		return nil
	}); err != nil {
		t.Fatalf("parseMessages: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d messages, want 2", len(got))
	}
	m0, m1 := got[0], got[1]
	if m0.typ != 42 || m0.flags != nlmFRequest || m0.seq != 7 || m0.pid != 9 {
		t.Fatalf("message[0] header: %+v", m0)
	}
	if m0.cmd != CmdFrameRX {
		t.Fatalf("message[0].cmd = %d, want %d", m0.cmd, CmdFrameRX)
	}
	ev := parseEvent(m0.cmd, m0.body)
	if ev.Ifindex != 3 || ev.EvType != EvIfUp {
		t.Fatalf("message[0] body did not decode: %+v", ev)
	}
	if m1.typ != nlmsgError || m1.seq != 7 {
		t.Fatalf("message[1] header: %+v", m1)
	}
	if len(m1.body) < 4 || int32(binary.NativeEndian.Uint32(m1.body[:4])) != 0 {
		t.Fatalf("message[1] errno body: %x", m1.body)
	}
}

// TestParseMessagesErrnoBody checks the negative-errno layout the client
// relies on when it turns an NLMSG_ERROR into a syscall.Errno.
func TestParseMessagesErrnoBody(t *testing.T) {
	msg := make([]byte, nlHeaderLen+4)
	binary.NativeEndian.PutUint32(msg[0:4], uint32(len(msg)))
	binary.NativeEndian.PutUint16(msg[4:6], nlmsgError)
	binary.NativeEndian.PutUint32(msg[16:20], uint32(0xffffffff-19+1)) // -ENODEV (19)
	var code int32
	if err := parseMessages(msg, func(m message) error {
		code = int32(binary.NativeEndian.Uint32(m.body[:4]))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code != -19 {
		t.Fatalf("errno code = %d, want -19", code)
	}
}

// TestBuildRequestAttrPadding checks that a 6-byte attribute is padded to a
// 4-byte boundary and that the attribute after it still decodes.
func TestBuildRequestAttrPadding(t *testing.T) {
	var raw [256]byte
	mac := [6]byte{1, 2, 3, 4, 5, 6}
	m, err := buildRequest(raw[:], 42, 0, 1, 1, CmdFrameTX, 1,
		attribute{typ: AttrMAC, data: mac[:]},
		u16attr(AttrFrameLen, 0x1234))
	if err != nil {
		t.Fatal(err)
	}
	// nl(16)+genl(4) + MAC attr 4+6=10 padded to 12 + u16 attr 4+2=6 padded to 8
	if want := 20 + 12 + 8; len(m) != want {
		t.Fatalf("len=%d want %d", len(m), want)
	}
	attrs := m[20:]
	if binary.NativeEndian.Uint16(attrs[0:2]) != 10 {
		t.Fatalf("MAC nla_len=%d want 10", binary.NativeEndian.Uint16(attrs[0:2]))
	}
	if attrs[10] != 0 || attrs[11] != 0 {
		t.Fatalf("padding bytes not zero: %x", attrs[10:12])
	}
	p, ok, err := findAttr(attrs, AttrFrameLen)
	if err != nil || !ok || len(p) != 2 || binary.NativeEndian.Uint16(p) != 0x1234 {
		t.Fatalf("attr after padded MAC: p=%x ok=%v err=%v", p, ok, err)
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
