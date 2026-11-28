package predict

import (
	"encoding/binary"
	"testing"
)

// These assertions pin the v1 feature meaning. A future wider-rate feature
// must use a different schema and leave existing model bundles on this path.
func TestV1BitrateSaturationIsPinned(t *testing.T) {
	for _, rate := range []uint16{24010, 48040, 60000, 65535} {
		got := Extract([]Observation{{TXRateKbps: rate, RXRateKbps: rate}})
		if got[7] != 256 || got[9] != 256 {
			t.Fatalf("v1 bitrate %d: TX=%d RX=%d, want both saturated at 256", rate, got[7], got[9])
		}
	}
	low := Extract([]Observation{{TXRateKbps: 12000, RXRateKbps: 12000}})
	if low[7] != 127 || low[9] != 127 {
		t.Fatalf("v1 bitrate 12000: TX=%d RX=%d, want 127", low[7], low[9])
	}
}

func TestV1BundleTagIsPinned(t *testing.T) {
	bundle, err := BundleWeights(make([]byte, weightsFileLen))
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle) != 950 || binary.LittleEndian.Uint16(bundle[8:10]) != 1 {
		t.Fatalf("legacy bundle changed: len=%d version=%d", len(bundle), binary.LittleEndian.Uint16(bundle[8:10]))
	}
}
