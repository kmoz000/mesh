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

func TestBTMFrameRequestModeBits(t *testing.T) {
	// bit 2 = disassoc imminent (0x04), bit 4 = abridged (0x10)
	frame := BTMFrame(1, 0x04|0x10, 0, 0xff, nil)
	if frame[3] != 0x14 {
		t.Fatalf("reqMode=%#02x want 0x14", frame[3])
	}
	// Disassoc imminent only
	frame = BTMFrame(1, 0x04, 0, 0xff, nil)
	if frame[3]&0x04 == 0 {
		t.Fatal("disassoc imminent bit not set")
	}
	if frame[3]&0x10 != 0 {
		t.Fatal("abridged bit unexpectedly set")
	}
	// Abridged only
	frame = BTMFrame(1, 0x10, 0, 0xff, nil)
	if frame[3]&0x10 == 0 {
		t.Fatal("abridged bit not set")
	}
	if frame[3]&0x04 != 0 {
		t.Fatal("disassoc imminent bit unexpectedly set")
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
