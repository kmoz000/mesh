package nl80211

import (
	"testing"
)

func TestParseMcastGroups(t *testing.T) {
	grp1 := nestedAttr(1,
		stringAttr(ctrlAttrMcastGrpName, "mlme"),
		u32attr(ctrlAttrMcastGrpID, 7))
	grp2 := nestedAttr(2,
		stringAttr(ctrlAttrMcastGrpName, "scan"),
		u32attr(ctrlAttrMcastGrpID, 8))
	grp3 := nestedAttr(3,
		stringAttr(ctrlAttrMcastGrpName, "regulatory"),
		u32attr(ctrlAttrMcastGrpID, 9))
	outer := nestedAttr(ctrlAttrMcastGroups, grp1, grp2, grp3)
	groups, err := parseMcastGroups(outer.data)
	if err != nil {
		t.Fatalf("parseMcastGroups: %v", err)
	}
	if len(groups) != 3 {
		t.Fatalf("got %d groups, want 3", len(groups))
	}
	want := []struct {
		name string
		id   uint32
	}{
		{"mlme", 7},
		{"scan", 8},
		{"regulatory", 9},
	}
	for i, w := range want {
		if groups[i].name != w.name || groups[i].id != w.id {
			t.Fatalf("group[%d] name=%q id=%d, want name=%q id=%d",
				i, groups[i].name, groups[i].id, w.name, w.id)
		}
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
	attrs := encodedAttrs(t,
		u32attr(nl80211AttrIfindex, 42),
		attribute{typ: nl80211AttrMAC, data: mac[:]},
		u32attr(nl80211AttrWiphyFreq, 5180))
	ev := parseEvent(CmdNewStation, attrs)
	if ev.Cmd != CmdNewStation {
		t.Fatalf("Cmd=%d want %d", ev.Cmd, CmdNewStation)
	}
	if ev.Ifindex != 42 {
		t.Fatalf("Ifindex=%d want 42", ev.Ifindex)
	}
	if ev.MAC != mac {
		t.Fatalf("MAC=%x want %x", ev.MAC, mac)
	}
	if ev.FreqMHz != 5180 {
		t.Fatalf("FreqMHz=%d want 5180", ev.FreqMHz)
	}
	if ev.Attrs == nil {
		t.Fatal("Attrs is nil")
	}
}

func TestParseEventPartial(t *testing.T) {
	attrs := encodedAttrs(t, u32attr(nl80211AttrIfindex, 7))
	ev := parseEvent(CmdDelStation, attrs)
	if ev.Cmd != CmdDelStation {
		t.Fatalf("Cmd=%d want %d", ev.Cmd, CmdDelStation)
	}
	if ev.Ifindex != 7 {
		t.Fatalf("Ifindex=%d want 7", ev.Ifindex)
	}
	if ev.MAC != ([6]byte{}) {
		t.Fatalf("MAC=%x want zero", ev.MAC)
	}
	if ev.FreqMHz != 0 {
		t.Fatalf("FreqMHz=%d want 0", ev.FreqMHz)
	}
}

func TestEventListenerCloseIdempotent(t *testing.T) {
	var l EventListener
	if err := l.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := (*EventListener)(nil).Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

// --- benchmarks (paper hot-path numbers) ---

func BenchmarkParseEvent(b *testing.B) {
	b.ReportAllocs()
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	// Build attrs the same way encodedAttrs does, but without *testing.T.
	var raw [512]byte
	attrs := []attribute{
		u32attr(nl80211AttrIfindex, 42),
		{typ: nl80211AttrMAC, data: mac[:]},
		u32attr(nl80211AttrWiphyFreq, 5180),
	}
	m, err := buildRequest(raw[:], 42, nlmFRequest, 7, 9, 1, 0, attrs...)
	if err != nil {
		b.Fatal(err)
	}
	encoded := append([]byte(nil), m[nlHeaderLen+genlHeaderLen:]...)
	for b.Loop() {
		parseEvent(CmdNewStation, encoded)
	}
}

func BenchmarkParseMcastGroups(b *testing.B) {
	b.ReportAllocs()
	grp1 := nestedAttr(1,
		stringAttr(ctrlAttrMcastGrpName, "mlme"),
		u32attr(ctrlAttrMcastGrpID, 7))
	grp2 := nestedAttr(2,
		stringAttr(ctrlAttrMcastGrpName, "scan"),
		u32attr(ctrlAttrMcastGrpID, 8))
	grp3 := nestedAttr(3,
		stringAttr(ctrlAttrMcastGrpName, "regulatory"),
		u32attr(ctrlAttrMcastGrpID, 9))
	outer := nestedAttr(ctrlAttrMcastGroups, grp1, grp2, grp3)
	for b.Loop() {
		parseMcastGroups(outer.data)
	}
}
