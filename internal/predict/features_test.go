package predict

import "testing"

func TestDeltaBytes32WrapAndReset(t *testing.T) {
	if got := deltaBytes(0xffff_ff00, 0x100, 32, 32); got != 512 {
		t.Fatalf("32-bit wrap delta = %d, want 512", got)
	}
	if got := deltaBytes(1000, 100, 32, 32); got != 0 {
		t.Fatalf("32-bit reset delta = %d, want 0", got)
	}
	if got := deltaBytes(1000, 2000, 32, 64); got != 0 {
		t.Fatalf("counter-width change delta = %d, want 0", got)
	}
	if got := deltaBytes(1<<32+1000, 1<<32+2000, 64, 64); got != 1000 {
		t.Fatalf("64-bit delta = %d, want 1000", got)
	}
}

// TestExtractSingleObservation verifies features from a one-element ring.
// Features requiring two samples should get neutral or zero values.
func TestExtractSingleObservation(t *testing.T) {
	obs := []Observation{{
		RSSI:       -50,
		NoiseDBm:   -90,
		TXRateKbps: 12000, // 1.2 Gbps
		RXRateKbps: 8000,
		BusyPct:    128,
		InactiveMs: 500,
	}}

	f := Extract(obs)

	// Feature 0: RSSI = (-50 + 30) / 70 * 256 = -20 * 256 / 70 = -73 (Q8.8).
	if f[0] != -73 {
		t.Errorf("f[0] RSSI = %d, want -73", f[0])
	}

	// Feature 1: no delta (single sample) → 0.
	if f[1] != 0 {
		t.Errorf("f[1] RSSI delta = %d, want 0", f[1])
	}

	// Feature 2: EWM needs 4+ samples → midpoint 128.
	if f[2] != q8half {
		t.Errorf("f[2] RSSI EWM = %d, want %d (midpoint)", f[2], q8half)
	}

	// Feature 3: variance needs 2+ samples → midpoint 128 (single sample).
	if f[3] != q8half {
		t.Errorf("f[3] variance = %d, want %d", f[3], q8half)
	}

	// Feature 6: RX retry → always 0.
	if f[6] != 0 {
		t.Errorf("f[6] RX retry = %d, want 0", f[6])
	}

	// Feature 7: TX bitrate = 12000 * 256 / 24010 ≈ 128.
	if f[7] < 125 || f[7] > 131 {
		t.Errorf("f[7] TX bitrate = %d, want ~128", f[7])
	}

	// Feature 15: Noise = (-90 + 60) / 50 * 256 = -30 * 256 / 50 = -153 (Q8.8).
	if f[15] != -153 {
		t.Errorf("f[15] noise = %d, want -153", f[15])
	}

	// Feature 16: BusyPct = 128 * 256 / 255 ≈ 128.
	if f[16] < 126 || f[16] > 130 {
		t.Errorf("f[16] busy = %d, want ~128", f[16])
	}
}

// TestExtractTwoObservations verifies delta and ratio features.
func TestExtractTwoObservations(t *testing.T) {
	ring := []Observation{
		{
			RSSI:       -40,
			TXRateKbps: 12000,
			RXRateKbps: 10000,
			TXRetries:  100,
			TXFailed:   10,
			TXPackets:  1000,
			TXBytes:    1000000,
			RXBytes:    2000000,
		},
		{
			RSSI:       -45,
			TXRateKbps: 10000,
			RXRateKbps: 9000,
			TXRetries:  200,
			TXFailed:   30,
			TXPackets:  2000,
			TXBytes:    2000000,
			RXBytes:    4000000,
		},
	}

	f := Extract(ring)

	// Feature 1: RSSI delta = (-45 - (-40)) / 30 * 256 = -5*256/30 = -42.
	if f[1] < -45 || f[1] > -40 {
		t.Errorf("f[1] RSSI delta = %d, want ~-42", f[1])
	}

	// Feature 4: TX retry ratio = (200-100)/(2000-1000) = 0.1 → 25 in Q8.8.
	if f[4] < 23 || f[4] > 28 {
		t.Errorf("f[4] TX retry ratio = %d, want ~25", f[4])
	}

	// Feature 5: TX fail ratio = (30-10)/(2000-1000) = 0.02 → 5 in Q8.8.
	if f[5] < 4 || f[5] > 6 {
		t.Errorf("f[5] TX fail ratio = %d, want ~5", f[5])
	}

	// Feature 8: TX bitrate delta = (10000-12000)/24010 * 256 = -21.
	if f[8] < -24 || f[8] > -19 {
		t.Errorf("f[8] TX bitrate delta = %d, want ~-21", f[8])
	}
}

// TestExtractEmptyRing returns midpoint for all features.
func TestExtractEmptyRing(t *testing.T) {
	f := Extract(nil)
	for i, v := range f {
		if v != q8half {
			t.Errorf("f[%d] = %d, want %d (midpoint for empty ring)", i, v, q8half)
		}
	}
}

// TestDeltaU32Wrap verifies the counter wrap detection.
func TestDeltaU32Wrap(t *testing.T) {
	// Normal forward.
	if d := deltaU32(100, 200); d != 100 {
		t.Errorf("forward delta = %d, want 100", d)
	}

	// Wrap: prev near max, cur near 0.
	prev := uint32(0xFFFFFF00)
	cur := uint32(0x00000100)
	d := deltaU32(prev, cur)
	expected := uint32(0x00000200) // 256 + 256
	if d != expected {
		t.Errorf("wrap delta = %d, want %d", d, expected)
	}

	// Reset: small backward step.
	if d := deltaU32(200, 100); d != 0 {
		t.Errorf("reset delta = %d, want 0", d)
	}
}

// TestExtractVariance verifies RSSI variance computation.
func TestExtractVariance(t *testing.T) {
	// 8 samples with identical RSSI → variance = 0.
	ring := make([]Observation, 8)
	for i := range ring {
		ring[i].RSSI = -50
		ring[i].TXRateKbps = 12000
		ring[i].RXRateKbps = 8000
	}

	f := Extract(ring)
	if f[3] != 0 {
		t.Errorf("constant RSSI variance = %d, want 0", f[3])
	}

	// 8 samples alternating between -40 and -60: variance = 100.
	// Normalized: 100 * 256 / 49 ≈ 522 → clamped to 256.
	for i := range ring {
		if i%2 == 0 {
			ring[i].RSSI = -40
		} else {
			ring[i].RSSI = -60
		}
	}

	f = Extract(ring)
	if f[3] != 256 {
		t.Errorf("high variance = %d, want 256 (clamped)", f[3])
	}
}
