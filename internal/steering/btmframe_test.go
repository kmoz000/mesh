package steering

import (
	"encoding/binary"
	"testing"
)

func TestBTMFrameBasic(t *testing.T) {
	nb := Neighbor{
		BSSID:     [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55},
		BSSIDInfo: 0x0000001e,
		OperClass: 81,
		Channel:   6,
		PhyType:   7,
	}
	frame := BTMFrame(1, 0x04, 100, 0xff, []Neighbor{nb})

	if len(frame) != 7+2+13 {
		t.Fatalf("len=%d want %d", len(frame), 7+2+13)
	}
	if frame[0] != CategoryWNM {
		t.Fatalf("category=%d want %d", frame[0], CategoryWNM)
	}
	if frame[1] != ActionBTMReq {
		t.Fatalf("action=%d want %d", frame[1], ActionBTMReq)
	}
	if frame[2] != 1 {
		t.Fatalf("dialogToken=%d want 1", frame[2])
	}
	if frame[3] != 0x04 {
		t.Fatalf("reqMode=%#02x want 0x04", frame[3])
	}
	if got := binary.LittleEndian.Uint16(frame[4:6]); got != 100 {
		t.Fatalf("disassocTimer=%d want 100", got)
	}
	if frame[6] != 0xff {
		t.Fatalf("validityInterval=%#02x want 0xff", frame[6])
	}
	// Neighbor report element
	if frame[7] != neighborReportTag {
		t.Fatalf("tag=%d want %d", frame[7], neighborReportTag)
	}
	if frame[8] != neighborFixedLen {
		t.Fatalf("tag len=%d want %d", frame[8], neighborFixedLen)
	}
	if frame[9] != 0x00 || frame[10] != 0x11 || frame[14] != 0x55 {
		t.Fatalf("BSSID mismatch in neighbor element")
	}
	if got := binary.LittleEndian.Uint32(frame[15:19]); got != 0x0000001e {
		t.Fatalf("BSSIDInfo=%#08x want 0x0000001e", got)
	}
	if frame[19] != 81 || frame[20] != 6 || frame[21] != 7 {
		t.Fatalf("oper/chan/phy=%d/%d/%d want 81/6/7", frame[19], frame[20], frame[21])
	}
}

func TestBTMFrameMultipleNeighbors(t *testing.T) {
	nbs := []Neighbor{
		{BSSID: [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}, OperClass: 81, Channel: 6, PhyType: 7},
		{BSSID: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}, OperClass: 128, Channel: 36, PhyType: 9},
	}
	frame := BTMFrame(2, 0x14, 50, 0xff, nbs)
	wantLen := 7 + 2*(2+neighborFixedLen)
	if len(frame) != wantLen {
		t.Fatalf("len=%d want %d", len(frame), wantLen)
	}
	// First neighbor at offset 7
	if frame[7] != neighborReportTag || frame[9] != 0x00 {
		t.Fatal("first neighbor mismatch")
	}
	// Second neighbor at offset 7+15=22
	off := 7 + 2 + neighborFixedLen
	if frame[off] != neighborReportTag {
		t.Fatalf("second tag=%d want %d", frame[off], neighborReportTag)
	}
	if frame[off+2] != 0xaa || frame[off+7] != 0xff {
		t.Fatal("second neighbor BSSID mismatch")
	}
	if frame[off+12] != 128 || frame[off+13] != 36 || frame[off+14] != 9 {
		t.Fatal("second neighbor oper/chan/phy mismatch")
	}
}

func TestBTMFrameNoNeighbors(t *testing.T) {
	frame := BTMFrame(5, 0, 0, 0xff, nil)
	if len(frame) != 7 {
		t.Fatalf("len=%d want 7", len(frame))
	}
	if frame[0] != CategoryWNM || frame[1] != ActionBTMReq || frame[2] != 5 {
		t.Fatal("header mismatch")
	}
	if binary.LittleEndian.Uint16(frame[4:6]) != 0 {
		t.Fatal("disassocTimer not zero")
	}
}

func TestNeighborBytes(t *testing.T) {
	nb := Neighbor{
		BSSID:     [6]byte{0xde, 0xad, 0xbe, 0xef, 0xca, 0xfe},
		BSSIDInfo: 0x12345678,
		OperClass: 131,
		Channel:   1,
		PhyType:   15,
	}
	b := nb.Bytes()
	if len(b) != neighborFixedLen {
		t.Fatalf("len=%d want %d", len(b), neighborFixedLen)
	}
	var got [6]byte
	copy(got[:], b[:6])
	if got != nb.BSSID {
		t.Fatalf("BSSID=%x want %x", got, nb.BSSID)
	}
	if binary.LittleEndian.Uint32(b[6:10]) != 0x12345678 {
		t.Fatal("BSSIDInfo mismatch")
	}
	if b[10] != 131 || b[11] != 1 || b[12] != 15 {
		t.Fatalf("tail=%d/%d/%d want 131/1/15", b[10], b[11], b[12])
	}
}

func TestRequestModeBitValues(t *testing.T) {
	// IEEE 802.11-2016 9.6.14.9 / hostapd WNM_BSS_TM_REQ_*.
	if ReqModePrefCandListIncluded != 0x01 {
		t.Fatalf("PrefCandListIncluded=%#02x want 0x01", ReqModePrefCandListIncluded)
	}
	if ReqModeAbridged != 0x02 {
		t.Fatalf("Abridged=%#02x want 0x02", ReqModeAbridged)
	}
	if ReqModeDisassocImminent != 0x04 {
		t.Fatalf("DisassocImminent=%#02x want 0x04", ReqModeDisassocImminent)
	}
	if ReqModeBSSTerminationIncl != 0x08 {
		t.Fatalf("BSSTerminationIncl=%#02x want 0x08", ReqModeBSSTerminationIncl)
	}
	if ReqModeESSDisassocImminent != 0x10 {
		t.Fatalf("ESSDisassocImminent=%#02x want 0x10", ReqModeESSDisassocImminent)
	}
}

func TestBTMFrameRequestModeBits(t *testing.T) {
	frame := BTMFrame(1, ReqModeDisassocImminent|ReqModeAbridged, 0, 0xff, nil)
	if frame[3] != 0x06 {
		t.Fatalf("reqMode=%#02x want 0x06", frame[3])
	}
	// Disassoc imminent only
	frame = BTMFrame(1, ReqModeDisassocImminent, 0, 0xff, nil)
	if frame[3]&ReqModeDisassocImminent == 0 {
		t.Fatal("disassoc imminent bit not set")
	}
	if frame[3]&ReqModeAbridged != 0 {
		t.Fatal("abridged bit unexpectedly set")
	}
	// Abridged only
	frame = BTMFrame(1, ReqModeAbridged, 0, 0xff, nil)
	if frame[3]&ReqModeAbridged == 0 {
		t.Fatal("abridged bit not set")
	}
	if frame[3]&ReqModeDisassocImminent != 0 {
		t.Fatal("disassoc imminent bit unexpectedly set")
	}
}

func TestBTMFramePreferenceSubelement(t *testing.T) {
	nbs := []Neighbor{
		{BSSID: [6]byte{1, 2, 3, 4, 5, 6}, OperClass: 81, Channel: 6, PhyType: 7, Preference: 255},
		{BSSID: [6]byte{7, 8, 9, 10, 11, 12}, OperClass: 128, Channel: 36, PhyType: 9}, // no subelement
	}
	frame := BTMFrame(3, ReqModePrefCandListIncluded, 0, 0xff, nbs)
	wantLen := 7 + (2 + 13 + 3) + (2 + 13)
	if len(frame) != wantLen {
		t.Fatalf("len=%d want %d", len(frame), wantLen)
	}
	// First element: length covers fixed part + subelement.
	if frame[7] != neighborReportTag || frame[8] != 16 {
		t.Fatalf("first elem tag/len=%d/%d want %d/16", frame[7], frame[8], neighborReportTag)
	}
	if frame[22] != candidatePrefSubelemID || frame[23] != 1 || frame[24] != 255 {
		t.Fatalf("pref subelement=%v want [3 1 255]", frame[22:25])
	}
	// Second element starts right after and has only the fixed part.
	off := 7 + 2 + 16
	if frame[off] != neighborReportTag || frame[off+1] != neighborFixedLen {
		t.Fatalf("second elem tag/len=%d/%d want %d/%d", frame[off], frame[off+1], neighborReportTag, neighborFixedLen)
	}
	if frame[off+2] != 7 || frame[off+12] != 128 || frame[off+13] != 36 || frame[off+14] != 9 {
		t.Fatalf("second neighbor body mismatch: %v", frame[off:off+15])
	}
}

func TestBTMActionFrameHeader(t *testing.T) {
	own := [6]byte{0x02, 0x11, 0x22, 0x33, 0x44, 0x55}
	sta := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	req := Request{StaMAC: sta, Abridged: true, DisassocTimer: 100}
	frame := BTMActionFrame(own, sta, 9, req)

	if len(frame) != 24+7 {
		t.Fatalf("len=%d want 31", len(frame))
	}
	if binary.LittleEndian.Uint16(frame[0:2]) != FrameControlAction {
		t.Fatalf("frame control=%#04x want %#04x", binary.LittleEndian.Uint16(frame[0:2]), FrameControlAction)
	}
	if frame[0] != 0xd0 || frame[1] != 0x00 {
		t.Fatalf("FC bytes=%x want d000", frame[0:2])
	}
	var da, sa, bssid [6]byte
	copy(da[:], frame[4:10])
	copy(sa[:], frame[10:16])
	copy(bssid[:], frame[16:22])
	if da != sta {
		t.Fatalf("DA=%x want %x", da, sta)
	}
	if sa != own || bssid != own {
		t.Fatalf("SA=%x BSSID=%x want both %x (cfg80211 requires SA == interface address)", sa, bssid, own)
	}
	body := frame[24:]
	if body[0] != CategoryWNM || body[1] != ActionBTMReq || body[2] != 9 {
		t.Fatalf("body header=%v", body[:3])
	}
	if body[3] != ReqModeAbridged|ReqModeDisassocImminent {
		t.Fatalf("reqMode=%#02x want %#02x", body[3], ReqModeAbridged|ReqModeDisassocImminent)
	}
	if got := binary.LittleEndian.Uint16(body[4:6]); got != 100 {
		t.Fatalf("disassocTimer=%d want 100", got)
	}
	if body[6] != 0xff {
		t.Fatalf("validity=%#02x want 0xff (default)", body[6])
	}
}

func TestBTMActionFramePreferredTargets(t *testing.T) {
	own := [6]byte{0x02, 1, 2, 3, 4, 5}
	req := Request{
		StaMAC:    [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Preferred: true,
		Targets: []Target{
			{BSSID: [6]byte{1, 1, 1, 1, 1, 1}, OperClass: 81, Channel: 6, PhyType: 7},
			{BSSID: [6]byte{2, 2, 2, 2, 2, 2}, OperClass: 128, Channel: 36, PhyType: 9},
		},
		ValidInterval: 50,
		DisassocTimer: 70000, // clamps to 0xffff
	}
	frame := BTMActionFrame(own, req.StaMAC, 1, req)
	body := frame[24:]
	if body[3] != ReqModePrefCandListIncluded|ReqModeDisassocImminent {
		t.Fatalf("reqMode=%#02x want %#02x", body[3], ReqModePrefCandListIncluded|ReqModeDisassocImminent)
	}
	if got := binary.LittleEndian.Uint16(body[4:6]); got != 0xffff {
		t.Fatalf("disassocTimer=%d want 65535 (clamped)", got)
	}
	if body[6] != 50 {
		t.Fatalf("validity=%d want 50", body[6])
	}
	// Each candidate carries a preference subelement, descending from 255.
	if len(body) != 7+2*(2+13+3) {
		t.Fatalf("body len=%d want %d", len(body), 7+2*(2+13+3))
	}
	if body[7+2+13] != candidatePrefSubelemID || body[7+2+13+2] != 255 {
		t.Fatalf("first pref=%v want [3 1 255]", body[7+2+13:7+2+13+3])
	}
	second := 7 + 2 + 16
	if body[second+2+13] != candidatePrefSubelemID || body[second+2+13+2] != 254 {
		t.Fatalf("second pref=%v want [3 1 254]", body[second+2+13:second+2+13+3])
	}
}

func TestBTMActionFramePreferredWithoutTargets(t *testing.T) {
	// Preferred without candidates must not claim a preferred list.
	req := Request{StaMAC: [6]byte{1, 2, 3, 4, 5, 6}, Preferred: true}
	frame := BTMActionFrame([6]byte{2, 0, 0, 0, 0, 1}, req.StaMAC, 1, req)
	if frame[24+3] != 0 {
		t.Fatalf("reqMode=%#02x want 0", frame[24+3])
	}
}

func BenchmarkBTMFrame(b *testing.B) {
	b.ReportAllocs()
	nbs := []Neighbor{
		{BSSID: [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}, BSSIDInfo: 0x1e, OperClass: 81, Channel: 6, PhyType: 7},
		{BSSID: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}, BSSIDInfo: 0x1e, OperClass: 128, Channel: 36, PhyType: 9},
	}
	for b.Loop() {
		BTMFrame(1, 0x14, 100, 0xff, nbs)
	}
}
