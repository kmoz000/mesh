package predict

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestV1GoldenFeaturesAndBundle(t *testing.T) {
	obs := []Observation{{RSSI: -55, TXRateKbps: 12000, RXRateKbps: 24010, NoiseDBm: -92, BusyPct: 127}, {RSSI: -54, TXRateKbps: 24010, RXRateKbps: 12000, NoiseDBm: -90, BusyPct: 64, DeltaMs: 2000}}
	want := Features{-87, 8, 128, 1, 128, 128, 0, 256, 128, 127, 0, 0, 0, 0, 0, -153, 64}
	if got := ExtractV1(obs); got != want {
		t.Fatalf("v1 golden features changed: got %v want %v", got, want)
	}
	if got := Extract(obs); got != want {
		t.Fatalf("Extract alias changed: %v", got)
	}
	raw := make([]byte, weightsFileLen)
	bundle, err := BundleWeights(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle) != 950 || !bytes.Equal(bundle[:8], bundleMagic[:]) || binary.LittleEndian.Uint16(bundle[8:10]) != 1 {
		t.Fatal("v1 header changed")
	}
	wantDigest := sha256.Sum256(raw)
	if !bytes.Equal(bundle[16:48], wantDigest[:]) {
		t.Fatal("v1 payload hash changed")
	}
	fullHash := sha256.Sum256(bundle)
	if hex.EncodeToString(fullHash[:]) != "db015a455b83a40b445796ed110490da0b0a1020adc6dc296ff27750b9df03ae" {
		t.Fatal("v1 bundle bytes changed")
	}
	parsed, err := ParseModelBundle(bundle)
	if err != nil || parsed.Version != 1 || parsed.V1 == nil || parsed.V2Weights != nil {
		t.Fatalf("v1 parse: %+v %v", parsed, err)
	}
	input := [InputSize]int16(want)
	if got := parsed.V1.Forward(input); got != [OutputSize]int32{} {
		t.Fatalf("v1 zero-model logits changed: %v", got)
	}
	binary.LittleEndian.PutUint16(raw[weightsFileLen-6:], 11)
	binary.LittleEndian.PutUint16(raw[weightsFileLen-4:], 65514)
	binary.LittleEndian.PutUint16(raw[weightsFileLen-2:], 33)
	bundle, err = BundleWeights(raw)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err = ParseModelBundle(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.V1.Forward(input); got != [OutputSize]int32{11, -22, 33} {
		t.Fatalf("v1 logits changed: %v", got)
	}
}

func TestV2RatesAndAvailability(t *testing.T) {
	for _, tc := range []struct {
		rate uint32
		want int16
	}{{24000, 115}, {48000, 123}, {64000, 127}, {120000, 134}, {160000, 137}, {^uint32(0), 256}} {
		got := ExtractV2([]ObservationV2{{TXRate100Kbps: tc.rate, RXRate100Kbps: tc.rate, HasTXRate: true, HasRXRate: true}})
		if got[7] != tc.want || got[9] != tc.want || got[17] != 256 || got[18] != 256 {
			t.Fatalf("rate %d: %v", tc.rate, got)
		}
	}
	missing := ExtractV2([]ObservationV2{{}})
	if missing[4] != 128 || missing[5] != 128 || missing[6] != 128 || missing[7] != 128 || missing[9] != 128 || missing[11] != 128 || missing[12] != 128 || missing[13] != 128 || missing[14] != 128 || missing[15] != 128 || missing[16] != 128 {
		t.Fatalf("missing mapped to healthy zero: %v", missing)
	}
	for i := 17; i < V2InputSize; i++ {
		if missing[i] != 0 {
			t.Fatalf("missing presence channel %d: %d", i, missing[i])
		}
	}
	if got := ExtractV2([]ObservationV2{{TXRate100Kbps: 24000, HasTXRate: true}, {TXRate100Kbps: 48000, HasTXRate: true}}); got[8] != 128 {
		t.Fatalf("relative 2x rate increase = %d, want 128", got[8])
	}
	if got := ExtractV2([]ObservationV2{{TXRate100Kbps: 160000, HasTXRate: true}, {TXRate100Kbps: 120000, HasTXRate: true}}); got[8] != -64 {
		t.Fatalf("relative high-rate decrease = %d, want -64", got[8])
	}
}

func TestV2CounterAvailabilityMasksDerivedValues(t *testing.T) {
	prev := ObservationV2{Observation: Observation{TXPackets: 100, TXRetries: 10, TXFailed: 2, TXBytes: 1000, RXBytes: 2000}, HasTXPackets: true, HasTXRetries: true, HasTXFailed: true, HasTXBytes: true, HasRXBytes: true}
	cur := prev
	cur.TXPackets, cur.TXRetries, cur.TXFailed = 200, 10, 2
	cur.TXBytes, cur.RXBytes = 3000, 4000
	full := ExtractV2([]ObservationV2{prev, cur})
	if full[4] != 0 || full[5] != 0 || full[11] != 0 || full[12] != 0 {
		t.Fatalf("present zero deltas not preserved: %v", full)
	}
	for i := 22; i < V2InputSize; i++ {
		if full[i] != 256 {
			t.Fatalf("present channel %d = %d", i, full[i])
		}
	}
	cur.HasTXRetries, cur.HasTXFailed, cur.HasTXBytes, cur.HasRXBytes = false, false, false, false
	masked := ExtractV2([]ObservationV2{prev, cur})
	if masked[4] != 128 || masked[5] != 128 || masked[11] != 128 || masked[12] != 128 {
		t.Fatalf("missing current counters look healthy: %v", masked)
	}
	for i := 23; i < V2InputSize; i++ {
		if masked[i] != 0 {
			t.Fatalf("missing channel %d = %d", i, masked[i])
		}
	}
	cur = prev
	prev.HasTXPackets, prev.HasTXBytes, prev.HasRXBytes = false, false, false
	masked = ExtractV2([]ObservationV2{prev, cur})
	if masked[4] != 128 || masked[5] != 128 || masked[11] != 128 || masked[12] != 128 {
		t.Fatalf("missing previous counters look healthy: %v", masked)
	}
}

func TestV2WindowRestarts(t *testing.T) {
	a := ObservationV2{Observation: Observation{RSSI: -50, TXPackets: 1000, TXRetries: 100, TXDurationUs: 5000}, HasTXDuration: true, HasTXPackets: true, HasTXRetries: true, Generation: 1, TXRate100Kbps: 64000, HasTXRate: true}
	b := a
	b.RSSI = -80
	b.TXPackets = 10
	b.TXRetries = 1
	b.TXDurationUs = 50
	b.Generation = 2
	b.TXRate100Kbps = 24000
	got := ExtractV2([]ObservationV2{a, b})
	if got[4] != 128 || got[8] != 128 || got[13] != 128 {
		t.Fatalf("generation reset used old counters: %v", got)
	}
	b.Generation = 1
	got = ExtractV2([]ObservationV2{a, b})
	if got[4] != 128 || got[8] != 128 || got[13] != 128 {
		t.Fatalf("counter reset used old counters: %v", got)
	}
}

func TestV2BundleRejectionsAndV1Isolation(t *testing.T) {
	v2, err := BundleWeightsV2(make([]byte, v2WeightBytes))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseModelBundle(v2)
	if err != nil || parsed.Version != 2 || parsed.V1 != nil || len(parsed.V2Weights) != v2WeightBytes {
		t.Fatalf("v2 parse: %+v %v", parsed, err)
	}
	typed := append([]byte(nil), v2...)
	binary.LittleEndian.PutUint16(typed[14:16], 1)
	service, err := ParseModelBundle(typed)
	if parsed.ServiceAdvisory || err != nil || !service.ServiceAdvisory {
		t.Fatal("V2 model purpose not distinguished")
	}
	binary.LittleEndian.PutUint16(typed[14:16], 2)
	if _, err := ParseModelBundle(typed); err == nil {
		t.Fatal("unknown V2 purpose enabled")
	}
	path := filepath.Join(t.TempDir(), "model.wmesh")
	if err := os.WriteFile(path, v2, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadVerifiedWeights(path); err == nil {
		t.Fatal("v2 entered production v1 loader")
	}
	if _, err := LoadModelBundle(path); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"v1 weights as v2", append([]byte(nil), v2[:v2HeaderLen+weightsFileLen]...)},
		{"unknown schema", corruptAt(v2, 16)},
		{"wrong feature count", corruptAt(v2, 10)},
		{"wrong weight count", corruptAt(v2, 12)},
		{"reserved", corruptAt(v2, 15)},
		{"payload", corruptAt(v2, v2HeaderLen)},
		{"truncated", v2[:len(v2)-1]},
		{"unknown version", corruptAt(v2, 8)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseModelBundle(tc.data); err == nil {
				t.Fatal("malformed bundle accepted")
			}
		})
	}
	if _, err := BundleWeightsV2(make([]byte, weightsFileLen)); err == nil {
		t.Fatal("v1 payload packaged as v2")
	}
}

func corruptAt(b []byte, pos int) []byte { out := append([]byte(nil), b...); out[pos] ^= 1; return out }
