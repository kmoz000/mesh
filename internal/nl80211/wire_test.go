package nl80211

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

func TestParseInterfaceChannelAndType(t *testing.T) {
	attrs := encodedAttrs(t,
		u32attr(nl80211AttrIfindex, 27), stringAttr(nl80211AttrIfname, "ath1"),
		u32attr(nl80211AttrWiphy, 2), u32attr(nl80211AttrIftype, nl80211IftypeAP),
		u32attr(nl80211AttrWiphyFreq, 5580), u32attr(nl80211AttrChannelWidth, 3), u8attr(nl80211Attr4Addr, 1))
	iface, ok, err := parseInterface(attrs)
	if err != nil || !ok || iface.Ifindex != 27 || iface.Name != "ath1" ||
		!iface.HaveFourAddr || iface.InvalidFourAddr || !iface.FourAddr || iface.Wiphy != 2 || iface.Type != InterfaceTypeAP || !iface.HaveFreq || iface.FreqMHz != 5580 || iface.WidthMHz != 80 {
		t.Fatalf("AP interface parse: %+v ok=%t err=%v", iface, ok, err)
	}
	noFreq := encodedAttrs(t,
		u32attr(nl80211AttrIfindex, 27), stringAttr(nl80211AttrIfname, "ath1"),
		u32attr(nl80211AttrWiphy, 2), u32attr(nl80211AttrIftype, nl80211IftypeAP))
	iface, ok, err = parseInterface(noFreq)
	if err != nil || !ok || iface.HaveFreq || iface.HaveFourAddr || iface.FourAddr || iface.WidthMHz != 0 {
		t.Fatalf("unknown AP channel not preserved: %+v ok=%t err=%v", iface, ok, err)
	}
	mac := [6]byte{2, 3, 4, 5, 6, 7}
	for _, raw := range [][]byte{{0}, {2}, {0, 0}} {
		extra := encodedAttrs(t, attribute{nl80211Attr4Addr, raw}, attribute{nl80211AttrMAC, mac[:]})
		got, ok, err := parseInterface(append(append([]byte(nil), noFreq...), extra...))
		if err != nil || !ok || !got.HaveFourAddr || got.FourAddr || got.InvalidFourAddr != (len(raw) != 1 || raw[0] != 0) || !got.HaveMAC || got.MAC != mac {
			t.Fatalf("four-address attribute %x: %+v ok=%t err=%v", raw, got, ok, err)
		}
	}
	missingPhy := encodedAttrs(t,
		u32attr(nl80211AttrIfindex, 27), stringAttr(nl80211AttrIfname, "ath1"),
		u32attr(nl80211AttrIftype, nl80211IftypeAP))
	if _, ok, err := parseInterface(missingPhy); err != nil || ok {
		t.Fatalf("accepted AP without wiphy: ok=%t err=%v", ok, err)
	}
}

func TestParseStation(t *testing.T) {
	mac := []byte{2, 1, 2, 3, 4, 5}
	var inactive, rx, tx [4]byte
	binary.NativeEndian.PutUint32(inactive[:], 1234)
	binary.NativeEndian.PutUint32(rx[:], 64350)
	binary.NativeEndian.PutUint32(tx[:], 38100)
	attrs := encodedAttrs(t,
		attribute{typ: nl80211AttrMAC, data: mac},
		nestedAttr(nl80211AttrStaInfo,
			attribute{typ: staInfoInactive, data: inactive[:]},
			attribute{typ: staInfoAssocAtBootTime, data: binary.NativeEndian.AppendUint64(nil, 88888888)},
			attribute{typ: staInfoConnectedTime, data: binary.NativeEndian.AppendUint32(nil, 30)},
			attribute{typ: staInfoSignal, data: []byte{0xd4}}, // int8(-44)
			nestedAttr(staInfoRxRate, attribute{typ: rateInfoBitrate32, data: rx[:]}),
			nestedAttr(staInfoTxRate, attribute{typ: rateInfoBitrate32, data: tx[:]}),
		),
	)
	s, ok, err := parseStation(attrs)
	if err != nil || !ok {
		t.Fatalf("parseStation ok=%v err=%v", ok, err)
	}
	if s.MAC != ([6]byte{2, 1, 2, 3, 4, 5}) || s.SignalDBm != -44 || s.InactiveMs != 1234 || s.AssocBootNS != 88888888 || s.ConnectedSeconds != 30 {
		t.Fatalf("station identity/metrics: %+v", s)
	}
	if s.RXBitrate100Kbps != 64350 || s.TXBitrate100Kbps != 38100 {
		t.Fatalf("station rates: %+v", s)
	}
	wantHave := StationHasInactive | StationHasSignal | StationHasRXBitrate | StationHasTXBitrate
	if s.Have != wantHave {
		t.Fatalf("Have=%#x want %#x", s.Have, wantHave)
	}
}

func TestParseStationAirtimeCounters(t *testing.T) {
	var txPackets, retries, failed [4]byte
	var rxBytes, txBytes, rxDuration, txDuration [8]byte
	var weight [2]byte
	binary.NativeEndian.PutUint32(txPackets[:], 1000)
	binary.NativeEndian.PutUint32(retries[:], 50)
	binary.NativeEndian.PutUint32(failed[:], 3)
	binary.NativeEndian.PutUint64(rxBytes[:], 12_000_000)
	binary.NativeEndian.PutUint64(txBytes[:], 34_000_000)
	binary.NativeEndian.PutUint64(rxDuration[:], 800_000)
	binary.NativeEndian.PutUint64(txDuration[:], 1_200_000)
	binary.NativeEndian.PutUint16(weight[:], 384)
	attrs := encodedAttrs(t,
		attribute{typ: nl80211AttrMAC, data: []byte{2, 3, 4, 5, 6, 7}},
		nestedAttr(nl80211AttrStaInfo,
			attribute{typ: staInfoTXPackets, data: txPackets[:]},
			attribute{typ: staInfoTXRetries, data: retries[:]},
			attribute{typ: staInfoTXFailed, data: failed[:]},
			attribute{typ: staInfoRXBytes64, data: rxBytes[:]},
			attribute{typ: staInfoTXBytes64, data: txBytes[:]},
			attribute{typ: staInfoRXDuration, data: rxDuration[:]},
			attribute{typ: staInfoTXDuration, data: txDuration[:]},
			attribute{typ: staInfoAirtimeWeight, data: weight[:]}))
	s, ok, err := parseStation(attrs)
	if err != nil || !ok {
		t.Fatalf("parseStation ok=%v err=%v", ok, err)
	}
	if s.TXPackets != 1000 || s.TXRetries != 50 || s.TXFailed != 3 ||
		s.RXBytes != 12_000_000 || s.TXBytes != 34_000_000 ||
		s.RXDurationUS != 800_000 || s.TXDurationUS != 1_200_000 || s.AirtimeWeight != 384 {
		t.Fatalf("airtime counters: %+v", s)
	}
	want := StationHasTXPackets | StationHasTXRetries | StationHasTXFailed |
		StationHasRXBytes | StationHasTXBytes | StationHasRXDuration |
		StationHasTXDuration | StationHasAirtimeWeight
	if s.Have&want != want {
		t.Fatalf("Have=%#x want bits %#x", s.Have, want)
	}
}

func TestParseStationByteCounterWidths(t *testing.T) {
	var rx32, tx32 [4]byte
	var rx64, tx64 [8]byte
	binary.NativeEndian.PutUint32(rx32[:], 1234)
	binary.NativeEndian.PutUint32(tx32[:], 5678)
	binary.NativeEndian.PutUint64(rx64[:], 1<<32+1234)
	binary.NativeEndian.PutUint64(tx64[:], 1<<32+5678)
	for _, tc := range []struct {
		name     string
		attrs    []attribute
		wantRX   uint64
		wantTX   uint64
		wantBits uint8
	}{
		{"32-only", []attribute{{typ: staInfoRXBytes32, data: rx32[:]}, {typ: staInfoTXBytes32, data: tx32[:]}}, 1234, 5678, 32},
		{"32-before-64", []attribute{{typ: staInfoRXBytes32, data: rx32[:]}, {typ: staInfoTXBytes32, data: tx32[:]}, {typ: staInfoRXBytes64, data: rx64[:]}, {typ: staInfoTXBytes64, data: tx64[:]}}, 1<<32 + 1234, 1<<32 + 5678, 64},
		{"64-before-32", []attribute{{typ: staInfoRXBytes64, data: rx64[:]}, {typ: staInfoTXBytes64, data: tx64[:]}, {typ: staInfoRXBytes32, data: rx32[:]}, {typ: staInfoTXBytes32, data: tx32[:]}}, 1<<32 + 1234, 1<<32 + 5678, 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs := encodedAttrs(t, attribute{typ: nl80211AttrMAC, data: []byte{2, 3, 4, 5, 6, 7}},
				nestedAttr(nl80211AttrStaInfo, tc.attrs...))
			s, ok, err := parseStation(attrs)
			if err != nil || !ok {
				t.Fatalf("parseStation ok=%v err=%v", ok, err)
			}
			if s.RXBytes != tc.wantRX || s.TXBytes != tc.wantTX ||
				s.RXBytesBits != tc.wantBits || s.TXBytesBits != tc.wantBits ||
				s.Have&(StationHasRXBytes|StationHasTXBytes) != StationHasRXBytes|StationHasTXBytes {
				t.Fatalf("byte counters: %+v", s)
			}
		})
	}
}

func TestBuildSetStationAirtimeWeightShape(t *testing.T) {
	mac := [6]byte{2, 3, 4, 5, 6, 7}
	var b [256]byte
	m, err := buildRequest(b[:], 42, nlmFRequest|nlmFAck, 11, 12, nl80211CmdSetSta, 0,
		u32attr(nl80211AttrIfindex, 9),
		attribute{typ: nl80211AttrMAC, data: mac[:]},
		u16attr(nl80211AttrAirtimeWeight, 512))
	if err != nil {
		t.Fatal(err)
	}
	if m[16] != nl80211CmdSetSta {
		t.Fatalf("command=%d want %d", m[16], nl80211CmdSetSta)
	}
	var gotWeight uint16
	if err := walkAttrs(m[20:], func(typ uint16, p []byte) error {
		if typ == nl80211AttrAirtimeWeight && len(p) >= 2 {
			gotWeight = binary.NativeEndian.Uint16(p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if gotWeight != 512 {
		t.Fatalf("weight=%d want 512", gotWeight)
	}
}

func TestParseSurveyInUse(t *testing.T) {
	var freq [4]byte
	var active, busy [8]byte
	binary.NativeEndian.PutUint32(freq[:], 6595)
	binary.NativeEndian.PutUint64(active[:], 9000)
	binary.NativeEndian.PutUint64(busy[:], 1200)
	attrs := encodedAttrs(t, nestedAttr(nl80211AttrSurveyInfo,
		attribute{typ: surveyFrequency, data: freq[:]},
		attribute{typ: surveyNoise, data: []byte{0xa0}}, // int8(-96)
		attribute{typ: surveyInUse},
		attribute{typ: surveyTime, data: active[:]},
		attribute{typ: surveyTimeBusy, data: busy[:]},
	))
	s, ok, err := parseSurvey(attrs)
	if err != nil || !ok {
		t.Fatalf("parseSurvey ok=%v err=%v", ok, err)
	}
	if s.FrequencyMHz != 6595 || s.NoiseDBm != -96 || s.TimeMs != 9000 || s.BusyMs != 1200 {
		t.Fatalf("survey: %+v", s)
	}
}

func TestBuildNewInterfaceShape(t *testing.T) {
	var b [256]byte
	m, err := buildRequest(b[:], 42, nlmFRequest|nlmFAck, 11, 12, nl80211CmdNewIf, 0,
		u32attr(nl80211AttrWiphy, 2), stringAttr(nl80211AttrIfname, "wmbhsta0"),
		u32attr(nl80211AttrIftype, nl80211IftypeStation), u8attr(nl80211Attr4Addr, 1))
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.NativeEndian.Uint32(m[:4]); int(got) != len(m) {
		t.Fatalf("length=%d want %d", got, len(m))
	}
	seen := map[uint16]bool{}
	if err := walkAttrs(m[20:], func(typ uint16, _ []byte) error { seen[typ] = true; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []uint16{nl80211AttrWiphy, nl80211AttrIfname, nl80211AttrIftype, nl80211Attr4Addr} {
		if !seen[typ] {
			t.Fatalf("attribute %d missing", typ)
		}
	}
}

func TestMeshPointInterfaceType(t *testing.T) {
	attrs := encodedAttrs(t,
		u32attr(nl80211AttrWiphy, 2),
		stringAttr(nl80211AttrIfname, "wmesh0"),
		u32attr(nl80211AttrIftype, nl80211IftypeMeshPoint))
	var got uint32
	if err := walkAttrs(attrs, func(typ uint16, p []byte) error {
		if typ == nl80211AttrIftype && len(p) >= 4 {
			got = binary.NativeEndian.Uint32(p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got != 7 {
		t.Fatalf("mesh iftype=%d want 7 (NL80211_IFTYPE_MESH_POINT)", got)
	}
}

func TestBuildVendorCmdShape(t *testing.T) {
	vendorPayload := []byte{0xde, 0xad, 0xbe, 0xef}
	var b [256]byte
	m, err := buildRequest(b[:], 42, nlmFRequest|nlmFAck, 11, 12, CmdVendor, 0,
		u32attr(nl80211AttrIfindex, 9),
		u32attr(nl80211AttrVendorID, QCAVendorID),
		u32attr(nl80211AttrVendorSubcmd, QCASubcmdGeneric),
		attribute{typ: nl80211AttrVendorData, data: vendorPayload})
	if err != nil {
		t.Fatal(err)
	}
	if m[16] != CmdVendor {
		t.Fatalf("command=%d want %d", m[16], CmdVendor)
	}
	seen := map[uint16]bool{}
	var gotVendorID uint32
	if err := walkAttrs(m[20:], func(typ uint16, p []byte) error {
		seen[typ] = true
		if typ == nl80211AttrVendorID && len(p) >= 4 {
			gotVendorID = binary.NativeEndian.Uint32(p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []uint16{nl80211AttrIfindex, nl80211AttrVendorID, nl80211AttrVendorSubcmd, nl80211AttrVendorData} {
		if !seen[typ] {
			t.Fatalf("attribute %d missing", typ)
		}
	}
	if gotVendorID != QCAVendorID {
		t.Fatalf("vendorID=%#x want %#x", gotVendorID, QCAVendorID)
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

func TestStationInactivityPresence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		have   bool
		fields []attribute
	}{
		{"omitted", false, nil},
		{"short", false, []attribute{{typ: staInfoInactive, data: []byte{0}}}},
		{"oversized", false, []attribute{{typ: staInfoInactive, data: make([]byte, 5)}}},
		{"zero", true, []attribute{u32attr(staInfoInactive, 0)}},
	} {
		attrs := encodedAttrs(t, attribute{typ: nl80211AttrMAC, data: []byte{2, 1, 2, 3, 4, 5}}, nestedAttr(nl80211AttrStaInfo, tc.fields...))
		s, ok, err := parseStation(attrs)
		if err != nil || !ok || (s.Have&StationHasInactive != 0) != tc.have || s.InactiveMs != 0 {
			t.Fatalf("%s: station=%+v ok=%v err=%v", tc.name, s, ok, err)
		}
	}
}
