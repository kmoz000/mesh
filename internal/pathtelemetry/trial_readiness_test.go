package pathtelemetry

import (
	"reflect"
	"testing"
	"time"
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
	if err != nil || len(wire) != 27 || wire[2] != 15 ||
		wire[18] != typeServiceMeasure || wire[20] != 6 {
		t.Fatalf("measurement readiness encoding: %x %v", wire, err)
	}
	var got Extras
	if err := Parse(wire, &got); err != nil || got.TrialReadiness != r {
		t.Fatalf("measurement readiness round trip: %+v %v", got.TrialReadiness, err)
	}
	for _, bad := range [][]byte{
		append(append([]byte(nil), wire...), wire[18:]...),
		func() []byte { b := append([]byte(nil), wire...); b[26]++; return b }(),
		append([]byte(nil), wire[18:]...),
	} {
		if err := Parse(bad, &got); err == nil {
			t.Fatalf("invalid measurement readiness extension accepted: %x", bad)
		}
	}
	// A decoder that only understands the original 15-byte readiness TLV can
	// ignore type 11. Its view remains a valid non-measured readiness record.
	if err := Parse(wire[:18], &got); err != nil || got.TrialReadiness.ServiceMeasureReady {
		t.Fatalf("base readiness changed: %+v %v", got.TrialReadiness, err)
	}
}

func TestSlowServiceNeedsExactCurrentAndMeasuredTarget(t *testing.T) {
	r := TrialReadiness{Present: true, Radio: 2, CurrentBSSID: [6]byte{2, 1, 2, 3, 4, 5},
		TargetBSSID: [6]byte{2, 1, 2, 3, 4, 6}, FrequencyMHz: 5180, ServiceMeasureReady: true,
		SlowService: SlowServiceEvidence{Samples: 3, BudgetMS: 6, MinConnectMS: 10, OldestAgeMS: 4800}}
	wire, err := Append(nil, Extras{TrialReadiness: r})
	if err != nil {
		t.Fatal(err)
	}
	const offset = 27 // 18-byte readiness and 9-byte measurement capability
	extension := wire[offset:]
	var got Extras
	if len(extension) != 16 || extension[0] != typeSlowService || Parse(wire, &got) != nil || got.TrialReadiness != r {
		t.Fatal(got, wire)
	}
	if Parse(append(append([]byte{}, extension...), wire[:offset]...), &got) != nil || got.TrialReadiness != r {
		t.Fatal("TLV order changed semantics")
	}
	for _, bad := range [][]byte{
		extension,
		append(append([]byte{}, wire[:18]...), extension...),
		append(append([]byte{}, wire...), extension...),
		func() []byte { b := append([]byte{}, wire...); b[offset+8]++; return b }(),
		func() []byte { b := append([]byte{}, wire...); b[offset+9] = 2; return b }(),
		func() []byte { b := append([]byte{}, wire...); b[offset+13] = 6; return b }(),
	} {
		if Parse(bad, &got) == nil || got.TrialReadiness != r {
			t.Fatal("invalid extension accepted or mutated parsed state")
		}
	}
	if got := r.SlowService.Aged(5200 * time.Millisecond); got.OldestAgeMS != 10000 {
		t.Fatal(got)
	}
	if got := r.SlowService.Aged(5200*time.Millisecond + 1); got.Valid() {
		t.Fatal(got)
	}
	if got := r.SlowService.Aged(time.Nanosecond); got.OldestAgeMS != 4801 {
		t.Fatal(got)
	}
}
