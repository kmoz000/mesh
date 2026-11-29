package main

import (
	"os"
	"strings"

	qsdktdma "wantasticmesh/internal/qsdk/tdma"
)

// writeQSDKTDMAStatus reports QSDK's radio-slot scheduler. This is separate
// from wmeshd's opt-in nl80211 per-station airtime-weight planner. The status
// path only reads driver debugfs files and never configures either scheduler.
func writeQSDKTDMAStatus(w *jsonWriter) {
	writeQSDKTDMAStatusAt(w, qsdktdma.DefaultRoot)
}

func writeQSDKTDMAStatusAt(w *jsonWriter, root string) {
	w.open("qsdk_tdma", '{')
	w.str("kind", "qsdk_driver_radio_slots")
	w.flag("read_only", true)
	entries, err := os.ReadDir(root)
	w.flag("available", err == nil)
	w.open("radios", '[')
	errors := 0
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "wifi") {
				continue
			}
			s, readErr := qsdktdma.ReadRadio(root, entry.Name())
			if readErr != nil {
				errors++
				continue
			}
			var active uint64
			var txDrops, rxDrops, txQueued, rxQueued uint64
			dropsComplete := len(s.Stats.Stations) > 0
			for _, sta := range s.Stats.Stations {
				if sta.Active {
					active++
				}
				txDrops += sta.TX.DroppedPackets
				rxDrops += sta.RX.DroppedPackets
				txQueued += sta.TX.Bytes
				rxQueued += sta.RX.Bytes
				dropsComplete = dropsComplete && sta.HaveTXQueue && sta.HaveRXQueue && sta.TX.HaveDroppedPackets && sta.RX.HaveDroppedPackets
			}
			w.open("", '{')
			w.str("radio", s.Radio)
			w.flag("enabled", s.Config.Enabled)
			w.num("group_policy", int64(s.Config.GroupPolicy))
			w.num("limit_mbps", int64(s.Config.LimitMbps))
			w.num("slot_ms", int64(s.Config.SlotMS))
			w.num("guard_ms", int64(s.Config.GuardMS))
			w.num("slot_count", int64(s.Config.SlotCount))
			w.num("vap_count", int64(s.Stats.VAPCount))
			w.num("round_ms", int64(s.Stats.RoundMS))
			w.unum("group_id_map", s.Stats.GroupIDMap)
			w.num("station_count", int64(len(s.Stats.Stations)))
			w.unum("active_station_count", active)
			w.unum("tx_queue_bytes", txQueued)
			w.unum("rx_queue_bytes", rxQueued)
			w.unum("tx_dropped_packets", txDrops)
			w.unum("rx_dropped_packets", rxDrops)
			w.flag("drop_counters_complete", dropsComplete)
			// Existing groups and peers can retain an earlier limit after
			// the radio configuration changes. Expose each driver readback.
			w.open("groups", '[')
			for _, g := range s.Stats.Groups {
				w.open("", '{')
				w.num("group_id", int64(g.ID))
				if g.HaveLimitMbps {
					w.unum("limit_mbps", uint64(g.LimitMbps))
				}
				w.close('}')
			}
			w.close(']')
			w.open("stations", '[')
			for _, sta := range s.Stats.Stations {
				w.open("", '{')
				w.str("mac", sta.MAC)
				w.str("bssid", sta.BSSID)
				if sta.GroupID >= 0 {
					w.num("group_id", int64(sta.GroupID))
				}
				w.flag("active", sta.Active)
				if sta.HaveLimitMbps {
					w.unum("limit_mbps", uint64(sta.LimitMbps))
				}
				if sta.HaveQuotaBytes {
					w.unum("quota_bytes", sta.QuotaBytes)
				}
				w.close('}')
			}
			w.close(']')
			w.close('}')
		}
	}
	w.close(']')
	if err != nil && !os.IsNotExist(err) {
		errors++
	}
	w.num("read_errors", int64(errors))
	w.close('}')
}
