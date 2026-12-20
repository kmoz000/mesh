package predict

import (
	"encoding/binary"
	"testing"
)

func TestV2ShadowBundleAndIntegerForward(t *testing.T) {
	raw := make([]byte, v2WeightBytes)
	put := func(index int, value int16) { binary.LittleEndian.PutUint16(raw[index*2:], uint16(value)) }
	put(0, 256)                                                                                   // input 0 -> hidden 0
	put(Hidden1Size*V2InputSize+Hidden1Size, 256)                                                 // hidden 0 -> second hidden 0
	put(Hidden1Size*V2InputSize+Hidden1Size+Hidden2Size*Hidden1Size+Hidden2Size+Hidden2Size, 256) // second hidden 0 -> class 1
	bundleBytes, err := BundleWeightsV2(raw)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := ParseModelBundle(bundleBytes)
	if err != nil {
		t.Fatal(err)
	}
	m, err := DecodeV2Shadow(bundle)
	if err != nil {
		t.Fatal(err)
	}
	var f FeaturesV2
	f[0] = 256
	if got := m.Forward(f); got != [3]int32{0, 256, 0} {
		t.Fatalf("V2 logits = %v", got)
	}
	if m.WeightsSHA256 == [32]byte{} {
		t.Fatal("model digest absent")
	}
	bundle.SchemaHash[0] ^= 1
	if _, err := DecodeV2Shadow(bundle); err == nil {
		t.Fatal("accepted wrong feature schema")
	}
	if _, err := DecodeV2Shadow(&ModelBundle{Version: 1}); err == nil {
		t.Fatal("accepted V1 bundle")
	}
}

func TestV2WindowReadyRejectsResetAndGap(t *testing.T) {
	window := make([]ObservationV2, 8)
	for i := range window {
		window[i].DeltaMs = 2000
		window[i].TXPackets = uint32(100 + i*20)
		window[i].HasTXPackets = true
		window[i].TXBytes = uint64(1000 + i*200)
		window[i].RXBytes = uint64(2000 + i*200)
		window[i].TXBytesBits = 32
		window[i].RXBytesBits = 32
	}
	if !V2WindowReady(window) {
		t.Fatal("complete window rejected")
	}
	window[6].Generation = 1
	if V2WindowReady(window) {
		t.Fatal("generation crossing accepted")
	}
	window[6].Generation = 0
	window[7].DeltaMs = 11000
	if V2WindowReady(window) {
		t.Fatal("stale gap accepted")
	}
	window[7].DeltaMs = 2000
	window[7].TXPackets = 1
	if V2WindowReady(window) {
		t.Fatal("counter reset accepted")
	}
}
