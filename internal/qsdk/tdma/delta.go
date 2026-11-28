package tdma

import (
	"errors"
	"fmt"
	"time"
)

var ErrCounterReset = errors.New("qsdk tdma: counter reset during sample")
var ErrStationChanged = errors.New("qsdk tdma: station set changed during sample")

// StationDelta describes one stable peer over a sampling window. Driver TX/RX
// bytes are queue counters, not TCP goodput or RF airtime. QuotaUsePct is an
// estimate of TX queue bytes divided by the driver's slot-byte budget; it is
// valid only when the slot and quota counters are present and unchanged.
type StationDelta struct {
	MAC              string  `json:"mac"`
	BSSID            string  `json:"bssid"`
	GroupID          int     `json:"group_id"`
	TXDriverBytes    uint64  `json:"tx_driver_bytes,omitempty"`
	RXDriverBytes    uint64  `json:"rx_driver_bytes,omitempty"`
	TXDriverMbps     float64 `json:"tx_driver_mbps,omitempty"`
	RXDriverMbps     float64 `json:"rx_driver_mbps,omitempty"`
	BytesValid       bool    `json:"bytes_valid"`
	TXDroppedPackets uint64  `json:"tx_dropped_packets,omitempty"`
	RXDroppedPackets uint64  `json:"rx_dropped_packets,omitempty"`
	DropsValid       bool    `json:"drops_valid"`
	AllocatedSlotMS  uint64  `json:"allocated_slot_ms,omitempty"`
	QuotaBudgetBytes float64 `json:"estimated_quota_budget_bytes,omitempty"`
	QuotaUsePct      float64 `json:"estimated_quota_use_pct,omitempty"`
	QuotaValid       bool    `json:"quota_valid"`
}

type Window struct {
	Radio     string         `json:"radio"`
	ElapsedMS int64          `json:"elapsed_ms"`
	Stations  []StationDelta `json:"stations"`
}

// Diff compares two read-only snapshots of the same radio. It rejects config
// changes, station churn and counter resets so an A/B trial cannot silently
// turn those events into false throughput or drop improvements.
func Diff(before, after Snapshot, elapsed time.Duration) (Window, error) {
	if before.Radio != after.Radio || before.Radio == "" {
		return Window{}, errors.New("qsdk tdma: radio changed during sample")
	}
	if elapsed <= 0 {
		return Window{}, errors.New("qsdk tdma: sample duration must be positive")
	}
	if before.Config != after.Config {
		return Window{}, errors.New("qsdk tdma: configuration changed during sample")
	}
	if before.Stats.VAPCount != after.Stats.VAPCount || before.Stats.GroupIDMap != after.Stats.GroupIDMap {
		return Window{}, ErrStationChanged
	}
	if len(before.Stats.Stations) != len(after.Stats.Stations) {
		return Window{}, ErrStationChanged
	}
	result := Window{Radio: before.Radio, ElapsedMS: elapsed.Milliseconds(), Stations: make([]StationDelta, 0, len(after.Stats.Stations))}
	old := make(map[string]Station, len(before.Stats.Stations))
	for _, s := range before.Stats.Stations {
		key := stationKey(s)
		if _, duplicate := old[key]; duplicate {
			return Window{}, ErrStationChanged
		}
		old[key] = s
	}
	for _, s := range after.Stats.Stations {
		key := stationKey(s)
		prev, ok := old[key]
		if !ok {
			return Window{}, ErrStationChanged
		}
		delete(old, key)
		if prev.Active != s.Active {
			return Window{}, ErrStationChanged
		}
		d := StationDelta{MAC: s.MAC, BSSID: s.BSSID, GroupID: s.GroupID}
		if prev.TX.HaveOutboundBytes && s.TX.HaveOutboundBytes && prev.RX.HaveOutboundBytes && s.RX.HaveOutboundBytes {
			if s.TX.OutboundBytes < prev.TX.OutboundBytes || s.RX.OutboundBytes < prev.RX.OutboundBytes {
				return Window{}, fmt.Errorf("%w: queue bytes for %s", ErrCounterReset, s.MAC)
			}
			d.BytesValid = true
			d.TXDriverBytes = s.TX.OutboundBytes - prev.TX.OutboundBytes
			d.RXDriverBytes = s.RX.OutboundBytes - prev.RX.OutboundBytes
			d.TXDriverMbps = float64(d.TXDriverBytes) * 8 / elapsed.Seconds() / 1e6
			d.RXDriverMbps = float64(d.RXDriverBytes) * 8 / elapsed.Seconds() / 1e6
		}
		if prev.TX.HaveDroppedPackets && s.TX.HaveDroppedPackets && prev.RX.HaveDroppedPackets && s.RX.HaveDroppedPackets {
			if s.TX.DroppedPackets < prev.TX.DroppedPackets || s.RX.DroppedPackets < prev.RX.DroppedPackets {
				return Window{}, fmt.Errorf("%w: queue drops for %s", ErrCounterReset, s.MAC)
			}
			d.DropsValid = true
			d.TXDroppedPackets = s.TX.DroppedPackets - prev.TX.DroppedPackets
			d.RXDroppedPackets = s.RX.DroppedPackets - prev.RX.DroppedPackets
		}
		if d.BytesValid && prev.HaveAllocatedSlotMS && s.HaveAllocatedSlotMS && prev.HaveQuotaBytes && s.HaveQuotaBytes &&
			prev.QuotaBytes == s.QuotaBytes && s.QuotaBytes > 0 && after.Config.SlotMS > 0 {
			if s.AllocatedSlotMS < prev.AllocatedSlotMS {
				return Window{}, fmt.Errorf("%w: allocated slots for %s", ErrCounterReset, s.MAC)
			}
			d.AllocatedSlotMS = s.AllocatedSlotMS - prev.AllocatedSlotMS
			if d.AllocatedSlotMS > 0 {
				d.QuotaBudgetBytes = float64(d.AllocatedSlotMS) / float64(after.Config.SlotMS) * float64(s.QuotaBytes)
				d.QuotaUsePct = float64(d.TXDriverBytes) / d.QuotaBudgetBytes * 100
				d.QuotaValid = true
			}
		}
		result.Stations = append(result.Stations, d)
	}
	return result, nil
}

func stationKey(s Station) string {
	return s.MAC + "/" + s.BSSID + "/" + fmt.Sprint(s.GroupID)
}
