package pathtelemetry

import (
	"bytes"
	"testing"
)

func TestParentStationRoundTripAndOwnership(t *testing.T) {
	ap := APBSS{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, FrequencyMHz: 5955, SSID: "wmesh-bh"}
	sta := ParentStation{BSSID: ap.BSSID, StationMAC: [6]byte{2, 6, 7, 8, 9, 10}, AgeMS: 120}
	e := Extras{NumAPBSS: 1, APBSS: [MaxAPBSS]APBSS{ap},
		NumParentStations: 1, ParentStations: [MaxParentStations]ParentStation{sta}}
	wire, err := Append(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	var got Extras
	if err := Parse(wire, &got); err != nil || got.NumParentStations != 1 || got.ParentStations[0] != sta {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	// Type 6 remains an optional unknown extension for older decoders.
	if err := Parse(append(append([]byte(nil), wire...), 6, 0, 1, 9), &got); err != nil {
		t.Fatalf("unknown noncritical extension: %v", err)
	}
	e.NumAPBSS = 0
	if _, err := Append(nil, e); err != ErrInvalid {
		t.Fatal("unowned station encoded")
	}
	if err := Parse(wire[15+len(ap.SSID):], &got); err != ErrInvalid {
		t.Fatal("unowned station parsed")
	}
	e.NumAPBSS = 1
	e.NumParentStations = 2
	e.ParentStations[1] = sta
	if _, err := Append(nil, e); err != ErrInvalid {
		t.Fatal("duplicate station encoded")
	}
	bad := append([]byte(nil), wire...)
	bad[len(bad)-2] = 255 // age exceeds MaxAgeMS
	if bytes.Equal(bad, wire) {
		t.Fatal("test did not mutate wire")
	}
	if err := Parse(bad, &got); err != ErrInvalid {
		t.Fatal("invalid age parsed")
	}
}
