package predict

import "time"

// CounterTraffic describes a single native nl80211 station byte counter.
// Values count bytes reported by the driver, including any driver-specific
// overhead; they are distinct from a TCP receiver's application goodput.
type CounterTraffic struct {
	CounterBytes  uint64  `json:"counter_bytes"`
	CounterBits   uint8   `json:"counter_bits"`
	DeltaBytes    uint64  `json:"delta_bytes"`
	BitsPerSecond float64 `json:"bits_per_second"`
}

// StationTrafficInterval is independent of the quantized model input. An
// unavailable direction is omitted, whereas a measured idle direction has a
// zero delta and a zero rate.
type StationTrafficInterval struct {
	IntervalNS int64           `json:"interval_ns"`
	TX         *CounterTraffic `json:"tx,omitempty"`
	RX         *CounterTraffic `json:"rx,omitempty"`
}

// MeasureStationTraffic requires adjacent observations of the same proven
// station identity. The caller enforces identity and sampling continuity.
func MeasureStationTraffic(previous, current ObservationV2, elapsed time.Duration) *StationTrafficInterval {
	if elapsed <= 0 || v2WindowBreak(previous, current) {
		return nil
	}
	direction := func(present bool, prev, cur uint64, prevBits, curBits uint8) *CounterTraffic {
		if !present || prevBits != curBits || (curBits != 32 && curBits != 64) ||
			(curBits == 32 && (prev > 0xffffffff || cur > 0xffffffff)) {
			return nil
		}
		delta := deltaBytes(prev, cur, prevBits, curBits)
		return &CounterTraffic{CounterBytes: cur, CounterBits: curBits, DeltaBytes: delta, BitsPerSecond: float64(delta) * 8 / elapsed.Seconds()}
	}
	tx := direction(previous.HasTXBytes && current.HasTXBytes, previous.TXBytes, current.TXBytes, previous.TXBytesBits, current.TXBytesBits)
	rx := direction(previous.HasRXBytes && current.HasRXBytes, previous.RXBytes, current.RXBytes, previous.RXBytesBits, current.RXBytesBits)
	if tx == nil && rx == nil {
		return nil
	}
	return &StationTrafficInterval{IntervalNS: elapsed.Nanoseconds(), TX: tx, RX: rx}
}
