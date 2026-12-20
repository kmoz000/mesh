package predict

import (
	"testing"
)

// sampleRing builds a realistic 8-sample observation ring.
func sampleRing() []Observation {
	ring := make([]Observation, 8)
	for i := range ring {
		ring[i] = Observation{
			RSSI:         -55 + int8(i%3),
			NoiseDBm:     -92,
			TXRateKbps:   12006,
			RXRateKbps:   11500,
			TXRetries:    uint32(1000 + i*50),
			TXFailed:     uint32(i),
			TXPackets:    uint32(10000 + i*500),
			BusyPct:      30,
			InactiveMs:   50,
			TXBytes:      uint64(50000000 + i*5000000),
			RXBytes:      uint64(45000000 + i*4500000),
			TXDurationUs: uint64(200000 + i*20000),
			RXDurationUs: uint64(180000 + i*18000),
		}
	}
	return ring
}

// sampleWeights returns an MLP with arbitrary non-zero weights for benchmarking.
func sampleWeights() *MLP {
	var m MLP
	v := int16(10)
	for i := range m.W1 {
		for j := range m.W1[i] {
			m.W1[i][j] = v
			v = (v*31 + 7) % 256
		}
		m.B1[i] = int16(i * 3)
	}
	for i := range m.W2 {
		for j := range m.W2[i] {
			m.W2[i][j] = v
			v = (v*31 + 7) % 256
		}
		m.B2[i] = int16(i * 5)
	}
	for i := range m.W3 {
		for j := range m.W3[i] {
			m.W3[i][j] = v
			v = (v*31 + 7) % 256
		}
		m.B3[i] = int16(i * 2)
	}
	return &m
}

// --- MLP inference ---

func BenchmarkMLPForward(b *testing.B) {
	m := sampleWeights()
	var input [InputSize]int16
	for i := range input {
		input[i] = int16(128 + i*7)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = m.Forward(input)
	}
}

// --- Feature extraction ---

func BenchmarkExtract8Samples(b *testing.B) {
	ring := sampleRing()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Extract(ring)
	}
}

func BenchmarkExtract1Sample(b *testing.B) {
	ring := sampleRing()[:1]
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Extract(ring)
	}
}

func BenchmarkExtract32Samples(b *testing.B) {
	ring := make([]Observation, 32)
	for i := range ring {
		ring[i] = Observation{
			RSSI:         -55 + int8(i%7),
			NoiseDBm:     -92,
			TXRateKbps:   12006 - uint16(i*100),
			RXRateKbps:   11500,
			TXRetries:    uint32(1000 + i*50),
			TXFailed:     uint32(i),
			TXPackets:    uint32(10000 + i*500),
			BusyPct:      uint8(30 + i%20),
			InactiveMs:   50,
			TXBytes:      uint64(50000000 + i*5000000),
			RXBytes:      uint64(45000000 + i*4500000),
			TXDurationUs: uint64(200000 + i*20000),
			RXDurationUs: uint64(180000 + i*18000),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Extract(ring)
	}
}

// --- Rules ---

func BenchmarkCheckRules(b *testing.B) {
	cur := Observation{
		RSSI:       -55,
		NoiseDBm:   -92,
		TXRateKbps: 12006,
		TXRetries:  1200,
		TXFailed:   5,
		TXPackets:  10500,
		BusyPct:    30,
		InactiveMs: 50,
	}
	prev := Observation{
		RSSI:       -53,
		NoiseDBm:   -92,
		TXRateKbps: 12006,
		TXRetries:  1000,
		TXFailed:   3,
		TXPackets:  10000,
		BusyPct:    28,
		InactiveMs: 40,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = CheckRules(cur, prev, 12006)
	}
}

// --- Full pipeline: rules + NN ---

func BenchmarkAssessRulesOnly(b *testing.B) {
	ring := sampleRing()
	p := &Predictor{Model: nil, MaxTXRate: 12006}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = p.Assess(ring)
	}
}

func BenchmarkAssessWithNN(b *testing.B) {
	ring := sampleRing()
	p := &Predictor{Model: sampleWeights(), MaxTXRate: 12006}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = p.Assess(ring)
	}
}

// --- Memory footprint ---

func BenchmarkMLPSizeOf(b *testing.B) {
	m := sampleWeights()
	// MLP struct size: report it once
	b.Logf("MLP struct size: %d bytes (W1=%d W2=%d W3=%d B1=%d B2=%d B3=%d)",
		InputSize*Hidden1Size*2+Hidden1Size*2+
			Hidden1Size*Hidden2Size*2+Hidden2Size*2+
			Hidden2Size*OutputSize*2+OutputSize*2,
		InputSize*Hidden1Size*2, Hidden1Size*Hidden2Size*2, Hidden2Size*OutputSize*2,
		Hidden1Size*2, Hidden2Size*2, OutputSize*2)
	_ = m
}

// Measure the per-sample computation for the embedded relay student. The input
// remains fixed while the teacher cycles, so Observe also exercises weight updates.
func BenchmarkRuleStudent(b *testing.B) {
	bundle, err := BuiltinRuleStudentBundle()
	if err != nil {
		b.Fatal(err)
	}
	base, err := DecodeV2Shadow(bundle)
	if err != nil {
		b.Fatal(err)
	}
	var ring []ObservationV2
	for _, obs := range sampleRing() {
		ring = append(ring, ObservationV2{
			Observation: obs, TXRate100Kbps: uint32(obs.TXRateKbps), RXRate100Kbps: uint32(obs.RXRateKbps),
			HasTXRate: true, HasRXRate: true, HasTXPackets: true, HasTXRetries: true, HasTXFailed: true,
			HasTXBytes: true, HasRXBytes: true,
		})
	}
	f := ExtractV2(ring)
	b.Run("predict", func(b *testing.B) {
		var student RuleStudent
		b.ReportAllocs()
		for b.Loop() {
			student.Predict(base, f)
		}
	})
	b.Run("observe", func(b *testing.B) {
		var student RuleStudent
		var teacher uint8
		b.ReportAllocs()
		for b.Loop() {
			student.Observe(base, f, teacher)
			teacher = (teacher + 1) % OutputSize
		}
	})
}
