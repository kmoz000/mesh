package pathtelemetry

import (
	"reflect"
	"testing"
)

func TestTrialReadinessTLVRoundTripAndNoncriticalExtension(t *testing.T) {
	want := TrialReadiness{Present: true, Radio: 3,
		CurrentBSSID: [6]byte{2, 1, 2, 3, 4, 5},
		TargetBSSID:  [6]byte{2, 1, 2, 3, 4, 6}, FrequencyMHz: 5955}
	wire, err := Append(nil, Extras{TrialReadiness: want})
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) != 18 || wire[0] != typeTrialReadiness || wire[2] != 15 || wire[0]&0x80 != 0 {
		t.Fatalf("readiness was not a bounded noncritical TLV: %x", wire)
	}
	var got Extras
	if err := Parse(wire, &got); err != nil || got.TrialReadiness != want {
		t.Fatalf("readiness round trip: %+v %v", got.TrialReadiness, err)
	}
	for _, bad := range [][]byte{
		append(append([]byte(nil), wire...), wire...),
		{typeTrialReadiness, 0, 14, 3, 2, 1, 2, 3, 4, 5, 2, 1, 2, 3, 4, 6, 0, 0},
		func() []byte { b := append([]byte(nil), wire...); copy(b[10:16], b[4:10]); return b }(),
	} {
		before := got
		if err := Parse(bad, &got); err == nil || !reflect.DeepEqual(got, before) {
			t.Fatalf("invalid readiness accepted or mutated output: %x %v", bad, err)
		}
	}
	// Unknown low-bit TLVs still skip, so a pre-readiness decoder's default
	// branch has the exact forward-compatible behavior used for type 5.
	unknown := append([]byte{6, 0, 1, 0x7f}, wire...)
	if err := Parse(unknown, &got); err != nil || got.TrialReadiness != want {
		t.Fatalf("noncritical extension failed: %+v %v", got, err)
	}
}

func TestTrialReadinessServiceMeasurementProofRoundTrip(t *testing.T) {
	r := TrialReadiness{Present: true, Radio: 2,
		CurrentBSSID: [6]byte{2, 1, 2, 3, 4, 5},
		TargetBSSID:  [6]byte{2, 1, 2, 3, 4, 6}, FrequencyMHz: 6595,
		ServiceMeasureReady: true}
	wire, err := Append(nil, Extras{TrialReadiness: r})
	if err != nil || len(wire) != 19 || wire[2] != 16 || wire[18] != 1 {
		t.Fatalf("measurement readiness encoding: %x %v", wire, err)
	}
	var got Extras
	if err := Parse(wire, &got); err != nil || got.TrialReadiness != r {
		t.Fatalf("measurement readiness round trip: %+v %v", got.TrialReadiness, err)
	}
	for _, flag := range []byte{0, 2, 255} {
		bad := append([]byte(nil), wire...)
		bad[18] = flag
		if err := Parse(bad, &got); err == nil {
			t.Fatalf("invalid measurement readiness flag %d accepted", flag)
		}
	}
}
