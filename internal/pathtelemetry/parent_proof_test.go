package pathtelemetry

import "testing"

func TestParentProofTLVRequiresOwnedAPAndExactChallenge(t *testing.T) {
	bssid := [6]byte{2, 3, 4, 5, 6, 7}
	station := [6]byte{2, 8, 9, 10, 11, 12}
	e := Extras{NumAPBSS: 1}
	e.APBSS[0] = APBSS{BSSID: bssid, FrequencyMHz: 5955, SSID: "mesh"}
	e.ParentProof = ParentProof{Present: true, Challenge: [16]byte{1}, BSSID: bssid, StationMAC: station, AgeMS: 20}
	encoded, err := Append(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	var got Extras
	if err := Parse(encoded, &got); err != nil || got.ParentProof != e.ParentProof {
		t.Fatalf("parent proof roundtrip: %+v, %v", got.ParentProof, err)
	}
	e.ParentProof.Challenge = [16]byte{}
	if _, err := Append(nil, e); err != ErrInvalid {
		t.Fatalf("zero challenge accepted: %v", err)
	}
	e.ParentProof.Challenge = [16]byte{1}
	e.ParentProof.BSSID[5]++
	if _, err := Append(nil, e); err != ErrInvalid {
		t.Fatalf("foreign AP proof accepted: %v", err)
	}
}

func TestParentProofTLVRejectsDuplicateAndMalformed(t *testing.T) {
	e := Extras{NumAPBSS: 1}
	e.APBSS[0] = APBSS{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, FrequencyMHz: 5955, SSID: "mesh"}
	e.ParentProof = ParentProof{Present: true, Challenge: [16]byte{2},
		BSSID: e.APBSS[0].BSSID, StationMAC: [6]byte{2, 6, 7, 8, 9, 10}}
	encoded, err := Append(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	proof := encoded[len(encoded)-33:]
	var out Extras
	if err := Parse(append(append([]byte(nil), encoded...), proof...), &out); err != ErrInvalid {
		t.Fatalf("duplicate proof accepted: %v", err)
	}
	bad := append([]byte(nil), encoded...)
	bad[len(bad)-2] = 0xff
	if err := Parse(bad, &out); err != ErrInvalid {
		t.Fatalf("invalid age accepted: %v", err)
	}
}
