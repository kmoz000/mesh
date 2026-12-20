package incident

import (
	"time"
	"wantasticmesh/internal/wmproto"
)

// FromAuthenticatedReport exposes only what today's wire record can prove.
// BusyPct and RetryPermil lack presence bits in v2, so even conspicuous
// values are advisory and cannot authorize an RF/attack verdict by themselves.
// A separate local collector may fill the missing presence and event fields.
func FromAuthenticatedReport(at time.Time, node wmproto.NodeID, boot wmproto.BootID,
	gpsExpected, hasPosition bool, p wmproto.PositionRecord,
	radio wmproto.RadioRecord, link wmproto.LinkRecord) Sample {
	return Sample{ObservedAt: at, Node: node, Boot: boot,
		GPS: GPSObservation{Expected: gpsExpected, Reported: hasPosition,
			FixValid: hasPosition && p.Valid(), HDOPTenths: p.HDOP},
		RF: RFObservation{Radio: radio.MAC, Peer: link.Peer,
			NoiseDBm: radio.NoiseDBm, HaveNoise: radio.NoiseDBm < 0,
			RSSIDBm: link.RSSI, HaveRSSI: link.RSSI < 0}}
}
