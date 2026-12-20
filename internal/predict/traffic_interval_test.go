package predict

import (
	"math"
	"testing"
	"time"
)

func TestStationTrafficResolution(t *testing.T) {
	prev := ObservationV2{Observation: Observation{TXBytes: 1_000_000, RXBytes: 12_000_000, TXBytesBits: 32, RXBytesBits: 64}, HasTXBytes: true, HasRXBytes: true}
	cur := prev
	cur.DeltaMs = 2000
	cur.TXBytes += 3_750_000
	cur.RXBytes += 7_500_000
	legacy := ExtractV2([]ObservationV2{prev, cur})
	if legacy[11] != 0 || legacy[12] != 0 {
		t.Fatalf("unexpected frozen Q8.8 inputs %v", legacy)
	}
	got := MeasureStationTraffic(prev, cur, 2*time.Second)
	if got == nil || got.IntervalNS != 2_000_000_000 || got.TX == nil || got.RX == nil ||
		*got.TX != (CounterTraffic{CounterBytes: 4_750_000, CounterBits: 32, DeltaBytes: 3_750_000, BitsPerSecond: 15_000_000}) ||
		*got.RX != (CounterTraffic{CounterBytes: 19_500_000, CounterBits: 64, DeltaBytes: 7_500_000, BitsPerSecond: 30_000_000}) {
		t.Fatalf("raw high-resolution paired rates %+v", got)
	}
	got = MeasureStationTraffic(prev, cur, 2*time.Second+time.Nanosecond)
	if got.IntervalNS != 2_000_000_001 || math.Abs(got.TX.BitsPerSecond-14_999_999.9925) > 0.000001 {
		t.Fatalf("submillisecond precision %+v", got.TX)
	}
}

func TestStationTrafficCounterValidity(t *testing.T) {
	prev := ObservationV2{Observation: Observation{TXBytes: 1000, RXBytes: 3000, TXBytesBits: 32, RXBytesBits: 64}, HasTXBytes: true, HasRXBytes: true}
	cur := prev
	idle := MeasureStationTraffic(prev, cur, 2*time.Second)
	if idle.TX == nil || idle.RX == nil || idle.TX.DeltaBytes != 0 || idle.RX.BitsPerSecond != 0 {
		t.Fatal("measured idle must remain available")
	}
	cur.HasTXBytes = false
	cur.RXBytes += 17
	got := MeasureStationTraffic(prev, cur, 2*time.Second)
	if got.TX != nil || got.RX.DeltaBytes != 17 {
		t.Fatal("absent TX must not suppress measured RX")
	}
	cur.HasRXBytes = false
	if MeasureStationTraffic(prev, cur, 2*time.Second) != nil {
		t.Fatal("both directions absent")
	}
	for _, tc := range []string{"width", "generation", "tx_reset", "rx_reset", "packet_reset", "time_zero", "time_back"} {
		cur = prev
		elapsed := 2 * time.Second
		switch tc {
		case "width":
			cur.TXBytesBits = 64
		case "generation":
			cur.Generation++
		case "tx_reset":
			cur.TXBytes--
		case "rx_reset":
			cur.RXBytes--
		case "packet_reset":
			prev.HasTXPackets = true
			prev.TXPackets = 10
			cur.HasTXPackets = true
			cur.TXPackets = 4
		case "time_zero":
			elapsed = 0
		case "time_back":
			elapsed = -time.Second
		}
		if MeasureStationTraffic(prev, cur, elapsed) != nil {
			t.Fatalf("emitted invalid interval for %s", tc)
		}
	}
	prev.TXBytes = 0xffff_ff00
	cur = prev
	cur.TXBytes = 0x100
	got = MeasureStationTraffic(prev, cur, 2*time.Second)
	if got == nil || got.TX.DeltaBytes != 512 || got.TX.BitsPerSecond != 2048 {
		t.Fatal("32-bit wrap")
	}
	cur = prev
	cur.TXBytes = 0x100000000
	got = MeasureStationTraffic(prev, cur, 2*time.Second)
	if got == nil || got.TX != nil || got.RX == nil {
		t.Fatal("out-of-range uint32 counter")
	}
}
