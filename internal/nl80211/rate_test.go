package nl80211

import "testing"

func TestDistinctDirectionalStationRates(t *testing.T) {
	attr := encodedAttrs(t, attribute{typ: nl80211AttrMAC, data: []byte{2, 0, 0, 0, 0, 1}},
		nestedAttr(nl80211AttrStaInfo,
			nestedAttr(staInfoRxRate, u32attr(rateInfoBitrate32, 115294), u8attr(rateEHTMCS, 13),
				u8attr(rateEHTNSS, 4), u8attr(rateEHTGI, 0), attribute{typ: rateWidth320}),
			nestedAttr(staInfoTxRate, u8attr(rateHEMCS, 0), u8attr(rateHENSS, 1),
				u8attr(rateHEGI, 2), attribute{typ: rateWidth80})))
	s, ok, err := parseStation(attr)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	rx, tx := s.RXPHY, s.TXPHY
	if rx.Mode != "EHT" || rx.MCS == nil || *rx.MCS != 13 || rx.NSS != 4 || rx.WidthMHz != 320 ||
		rx.GuardNS != 800 || s.RXBitrate100Kbps != 115294 {
		t.Fatalf("RX = %+v", rx)
	}
	if tx.Mode != "HE" || tx.MCS == nil || *tx.MCS != 0 || tx.NSS != 1 || tx.WidthMHz != 80 ||
		tx.GuardNS != 3200 || s.Have&StationHasTXBitrate != 0 {
		t.Fatalf("TX = %+v", tx)
	}
}

func TestIncompleteStationRate(t *testing.T) {
	bits, d := parseStationRate(encodedAttrs(t, u32attr(rateInfoBitrate32, 24020)))
	if bits != 24020 || d != (RateDetails{}) {
		t.Fatalf("bitrate-only decoded as %+v at %d", d, bits)
	}
	_, d = parseStationRate(encodedAttrs(t, u8attr(rateVHTNSS, 2), attribute{typ: rateShortGI}, attribute{typ: rateWidth80P80}))
	if d.Mode != "VHT" || d.NSS != 2 || d.MCS != nil || d.GuardNS != 400 || !d.Noncontiguous || d.WidthMHz != 160 {
		t.Fatalf("partial VHT: %+v", d)
	}
	bits, d = parseStationRate(encodedAttrs(t, u32attr(rateInfoBitrate32, 24020), u8attr(rateVHTMCS, 9), u8attr(rateHENSS, 2)))
	if bits != 24020 || d != (RateDetails{}) {
		t.Fatalf("mixed families: %+v", d)
	}
}
