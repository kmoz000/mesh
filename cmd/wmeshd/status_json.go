package main

import (
	"os"
	"sort"
	"strconv"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/gnss"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/predict"
	"wantasticmesh/internal/qsdk/peerstats"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

// Machine-readable status, written beside the human-readable graph. It is
// the contract a management agent reads: one JSON object, replaced atomically,
// holding what this daemon knows and nothing secret (no keys, no SAE
// password). Field names are stable; new fields may be added, so readers must
// ignore unknown ones. "schema" changes only when a field changes meaning.
//
// The document is written by hand: every value is a number, a boolean, a hex
// id or a short label, and the daemon stays free of encoding/json.

const statusSchema = 1

type jsonWriter struct {
	b     []byte
	first []bool
}

func (w *jsonWriter) sep() {
	if n := len(w.first); n > 0 {
		if !w.first[n-1] {
			w.b = append(w.b, ',')
		}
		w.first[n-1] = false
	}
}

func (w *jsonWriter) key(k string) {
	w.sep()
	w.b = appendJSONString(w.b, k)
	w.b = append(w.b, ':')
}

func (w *jsonWriter) open(k string, c byte) {
	if k != "" {
		w.key(k)
	} else {
		w.sep()
	}
	w.b = append(w.b, c)
	w.first = append(w.first, true)
}

func (w *jsonWriter) close(c byte) {
	w.b = append(w.b, c)
	w.first = w.first[:len(w.first)-1]
}

func (w *jsonWriter) str(k, v string)         { w.key(k); w.b = appendJSONString(w.b, v) }
func (w *jsonWriter) num(k string, v int64)   { w.key(k); w.b = strconv.AppendInt(w.b, v, 10) }
func (w *jsonWriter) unum(k string, v uint64) { w.key(k); w.b = strconv.AppendUint(w.b, v, 10) }

// item writes a bare integer value inside an array (no key).
func (w *jsonWriter) item(v int64) { w.sep(); w.b = strconv.AppendInt(w.b, v, 10) }

// strItem writes a bare string value inside an array (no key).
func (w *jsonWriter) strItem(v string) { w.sep(); w.b = appendJSONString(w.b, v) }
func (w *jsonWriter) float(k string, v float64, prec int) {
	w.key(k)
	w.b = strconv.AppendFloat(w.b, v, 'f', prec, 64)
}
func (w *jsonWriter) flag(k string, v bool) { w.key(k); w.b = strconv.AppendBool(w.b, v) }
func (w *jsonWriter) hex(k string, v []byte) {
	w.key(k)
	w.b = append(w.b, '"')
	const digits = "0123456789abcdef"
	for _, c := range v {
		w.b = append(w.b, digits[c>>4], digits[c&0x0f])
	}
	w.b = append(w.b, '"')
}

// appendJSONString appends s as a JSON string. Control characters, quotes and
// backslashes are escaped; other bytes pass through (valid UTF-8 stays valid).
func appendJSONString(b []byte, s string) []byte {
	const digits = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c < 0x20:
			b = append(b, '\\', 'u', '0', '0', digits[c>>4], digits[c&0x0f])
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}

// radioBandName names a wire band code; "" when it is not one this build knows.
func radioBandName(band uint8) string {
	switch radio.Band(band) {
	case radio.Band24:
		return "2.4GHz"
	case radio.Band5:
		return "5GHz"
	case radio.Band6:
		return "6GHz"
	}
	return ""
}

// radioIdent names a radio locally: the interface carrying it and the MAC
// (BSSID) it uses, as 12 lowercase hex digits without separators. The wire
// Report carries neither, so only a node's own radios have them; both are ""
// when unknown.
type radioIdent struct {
	Iface string
	MAC   string
}

// writeRadios emits radios; idents, when non-nil, is aligned with radios by
// position and supplies "iface" and "mac". Every radio object carries both
// keys ("" when unknown) so readers need not test for their presence.
func writeRadios(w *jsonWriter, radios []wmproto.RadioRecord, idents []radioIdent) {
	w.open("radios", '[')
	for i, r := range radios {
		var id radioIdent
		if i < len(idents) {
			id = idents[i]
		}
		w.open("", '{')
		w.num("index", int64(r.Index))
		w.str("iface", id.Iface)
		w.str("mac", id.MAC)
		w.num("band_code", int64(r.Band))
		if label := radioBandName(r.Band); label != "" {
			w.str("band", label)
		}
		w.num("channel", int64(r.Channel))
		w.num("width_mhz", int64(r.Width))
		w.num("tx_power_dbm", int64(r.TxPower))
		w.num("utilization", int64(r.Utilization))
		w.flag("backhaul", r.Flags&wmproto.RadioBackhaul != 0)
		w.flag("mlo", r.Flags&wmproto.RadioMLO != 0)
		if r.Flags&wmproto.RadioMLO != 0 {
			w.num("mld_link", int64(r.MLDLink))
		}
		w.close('}')
	}
	w.close(']')
}

func writeLinks(w *jsonWriter, links []wmproto.LinkRecord) {
	w.open("links", '[')
	for _, l := range links {
		w.open("", '{')
		w.hex("peer_mac", l.Peer[:])
		w.num("radio", int64(l.LocalRadio))
		w.num("rssi_dbm", int64(l.RSSI))
		w.num("age_ms", int64(l.AgeMs))
		w.num("confidence", int64(l.Confidence))
		w.flag("backhaul", l.Flags&wmproto.LinkBackhaul != 0)
		w.flag("bidirectional", l.Flags&wmproto.LinkBidirectional != 0)
		w.flag("mlo", l.Flags&wmproto.LinkMLO != 0)
		w.flag("approximate", l.Flags&wmproto.LinkApprox != 0)
		w.flag("anomaly", l.Flags&wmproto.LinkAnomaly != 0)
		w.flag("degrading", l.Flags&wmproto.LinkDegrading != 0)
		w.close('}')
	}
	w.close(']')
}

func writeLinkTelemetry(w *jsonWriter, telem []linkTelemetry) {
	w.open("link_telemetry", '[')
	for _, t := range telem {
		w.open("", '{')
		w.hex("peer_mac", t.Peer[:])
		w.num("radio", int64(t.LocalRadio))
		if t.Interface != "" {
			w.str("interface", t.Interface)
			w.num("ifindex", int64(t.Ifindex))
		}
		if r := t.NativeRate; r != nil {
			w.open("qsdk_data_rate", '{')
			w.unum("last_tx_kbps", uint64(r.LastTXKbps))
			w.unum("last_rx_kbps", uint64(r.LastRXKbps))
			w.str("sampled_at", r.SampledAt.Format(time.RFC3339Nano))
			w.close('}')
		}
		w.num("signal_dbm", int64(t.SignalDBm))
		w.float("tx_mbps", t.TxMbps, 1)
		w.float("rx_mbps", t.RxMbps, 1)
		w.num("tx_bytes", int64(t.TxBytes))
		w.num("rx_bytes", int64(t.RxBytes))
		w.num("tx_bytes_bits", int64(t.TxBytesBits))
		w.num("rx_bytes_bits", int64(t.RxBytesBits))
		w.flag("signal_available", t.HaveSignal)
		writeRateDetails(w, "tx_phy", t.TXPHY)
		writeRateDetails(w, "rx_phy", t.RXPHY)
		w.flag("tx_rate_available", t.HaveTxRate)
		w.flag("rx_rate_available", t.HaveRxRate)
		w.flag("tx_packets_available", t.HaveTxPackets)
		w.flag("tx_retries_available", t.HaveTxRetries)
		w.flag("tx_failed_available", t.HaveTxFailed)
		w.flag("tx_bytes_available", t.HaveTxBytes)
		w.flag("rx_bytes_available", t.HaveRxBytes)
		w.flag("tx_duration_available", t.HaveTxDuration)
		w.flag("rx_duration_available", t.HaveRxDuration)
		if t.HaveTxDuration {
			w.unum("tx_duration_us", t.TxDurationUs)
		}
		if t.HaveRxDuration {
			w.unum("rx_duration_us", t.RxDurationUs)
		}
		w.flag("model_sample_complete", t.ModelSampleComplete)
		w.num("tx_packets", int64(t.TxPackets))
		w.num("rx_packets", int64(t.RxPackets))
		w.num("tx_retries", int64(t.TxRetries))
		w.num("tx_failed", int64(t.TxFailed))
		w.num("inactive_ms", int64(t.InactiveMs))
		w.close('}')
	}
	w.close(']')
}

func writeSurveys(w *jsonWriter, surveys []surveyInfo) {
	w.open("surveys", '[')
	for _, s := range surveys {
		w.open("", '{')
		w.num("freq_mhz", int64(s.FreqMHz))
		w.num("noise_dbm", int64(s.NoiseDBm))
		w.num("active_ms", int64(s.ActiveMs))
		w.num("busy_ms", int64(s.BusyMs))
		var pct float64
		if s.ActiveMs > 0 {
			pct = float64(s.BusyMs) / float64(s.ActiveMs) * 100
			if pct > 100 {
				pct = 100
			}
		}
		w.float("utilization_pct", pct, 1)
		w.close('}')
	}
	w.close(']')
}

// writeTransport emits the agent's transport descriptor with latency
// diagnostics: RTT, timestamp sources, socket features, and NIC coalesce.
func writeTransport(w *jsonWriter, s agentStatus) {
	w.open("transport", '{')
	w.str("type", "l2")
	w.str("ethertype", "0x88b5")
	w.num("interfaces", int64(s.TransportIfaces))
	w.flag("rx_timestamp", s.TransportFeat.RxTimestamp)
	w.flag("vo_requested", s.TransportFeat.Priority)
	w.num("so_priority", 262) // 256+6 → UP 6 → AC_VO in mac80211; verify on-air AC with tx stats
	w.num("busy_poll_us", int64(s.TransportFeat.BusyPollUS))
	if s.RTTUS > 0 {
		w.num("rtt_us", s.RTTUS)
	}
	w.str("rx_ts_source", s.RxTsSource)
	w.str("tx_ts_source", s.TxTsSource)
	writeCoalesce(w, s.Coalesce)
	w.close('}')
}

// writeTransportFeat emits a transport block for the controller (no RTT
// per se — that is per-node — but the socket features are diagnostic).
func writeTransportFeat(w *jsonWriter, feat transport.Features) {
	w.open("transport", '{')
	w.str("type", "l2")
	w.str("ethertype", "0x88b5")
	w.flag("rx_timestamp", feat.RxTimestamp)
	if feat.RxTimestamp {
		w.str("rx_ts_source", "kernel_sw")
	} else {
		w.str("rx_ts_source", "user")
	}
	w.str("tx_ts_source", "user")
	w.flag("vo_requested", feat.Priority)
	w.num("so_priority", 262)
	w.num("busy_poll_us", int64(feat.BusyPollUS))
	w.close('}')
}

// writeCoalesce emits the per-interface NIC interrupt coalescing parameters.
// High coalesce values add receive latency that the daemon cannot remove.
func writeCoalesce(w *jsonWriter, coals []ifaceCoalesce) {
	w.open("coalesce", '[')
	for _, ic := range coals {
		w.open("", '{')
		w.str("interface", ic.Name)
		w.flag("supported", ic.Coalesce.Supported)
		if ic.Coalesce.Supported {
			w.num("rx_usecs", int64(ic.Coalesce.RxUsecs))
			w.num("rx_max_frames", int64(ic.Coalesce.RxMaxFrames))
			w.flag("rx_adaptive", ic.Coalesce.RxUseAdaptive)
			w.num("tx_usecs", int64(ic.Coalesce.TxUsecs))
			w.num("tx_max_frames", int64(ic.Coalesce.TxMaxFrames))
			w.flag("tx_adaptive", ic.Coalesce.TxUseAdaptive)
		}
		w.close('}')
	}
	w.close(']')
}

func writePosition(w *jsonWriter, has bool, p wmproto.PositionRecord) {
	w.open("position", '{')
	w.flag("gps", has)
	w.flag("fix", has && p.Valid())
	if has && p.Valid() {
		w.float("lat", p.LatDeg(), 7)
		w.float("lon", p.LonDeg(), 7)
		w.num("alt_m", int64(p.AltMeters()))
	}
	w.close('}')
}

func statusHeader(w *jsonWriter, role string, self wmproto.NodeID, network wmproto.NetworkID, now, started time.Time) {
	w.num("schema", statusSchema)
	w.str("role", role)
	w.hex("node_id", self[:])
	w.hex("network_id", network[:])
	w.str("at", now.UTC().Format(time.RFC3339))
	w.num("uptime_s", int64(now.Sub(started).Seconds()))
}

// planFor runs the coordination engine on authenticated reports. A live
// control exchange does not make old radio telemetry fresh. Only measured
// backhaul station observations with the local bidirectional flag may establish
// a usable link in this status plan. That flag alone does not prove a reverse
// forwarding path or qualify a parent switch.
func planFor(nodes []controller.Node) coord.Plan {
	states := make([]coord.NodeState, 0, len(nodes))
	for i := range nodes {
		nd := &nodes[i]
		telemetryStale := nd.Stale || nd.TelemetryStale
		radios := make([]coord.Radio, 0, nd.NumRadios)
		hasBHRadio := false
		for j := 0; j < nd.NumRadios && !telemetryStale; j++ {
			r := nd.Radios[j]
			bh := r.Flags&wmproto.RadioBackhaul != 0
			hasBHRadio = hasBHRadio || bh
			radios = append(radios, coord.Radio{
				Node: nd.ID, Index: r.Index, Band: r.Band,
				Channel: r.Channel, Width: r.Width, Backhaul: bh,
			})
		}
		hasBHLink := false
		var bestDBm int8
		for j := 0; j < nd.NumLinks && !telemetryStale; j++ {
			l := nd.Links[j]
			if usableReportedBackhaul(l) {
				hasBHLink = true
				if bestDBm == 0 || l.RSSI > bestDBm {
					bestDBm = l.RSSI
				}
			}
		}
		states = append(states, coord.NodeState{
			ID: nd.ID, Radios: radios, Stale: telemetryStale,
			HasBackhaulRadio: hasBHRadio, HasBackhaulLink: hasBHLink, BackhaulDBm: bestDBm,
		})
	}
	return coord.Engine{WeakBackhaulDBm: -75}.Tick(states, coord.AllAdjacent{})
}

// AgeMs is nl80211 station inactivity, not the age of the authenticated
// Report. A quiet but associated peer may have a large AgeMs, so freshness is
// governed by Node.TelemetryStale. Approximate or one-sided observations cannot
// even establish the local associated link used by this status plan.
func usableReportedBackhaul(l wmproto.LinkRecord) bool {
	return l.Flags&(wmproto.LinkBackhaul|wmproto.LinkBidirectional) ==
		(wmproto.LinkBackhaul|wmproto.LinkBidirectional) &&
		l.Flags&wmproto.LinkApprox == 0 && l.Confidence > 32
}

// meshConnected reports whether active agents share a fresh reported backhaul
// graph. A shared backhaul AP is a virtual vertex: the controller's own AP
// does not appear in the agent node list, but two agents linked to that BSSID
// are connected through it. This is RF-report connectivity, not a data-plane
// forwarding probe. Radio MACs are preferred over synthetic node IDs.
func meshConnected(nodes []controller.Node) bool {
	// Collect non-stale node indices.
	active := make([]int, 0, len(nodes))
	for i := range nodes {
		if !nodes[i].Stale {
			active = append(active, i)
		}
	}
	if len(active) <= 1 {
		return true
	}
	type mac6 = [6]byte
	macToIdx := make(map[mac6]int, len(active)*2)
	for _, idx := range active {
		if nodes[idx].TelemetryStale {
			continue
		}
		var m mac6
		copy(m[:], nodes[idx].ID[:6])
		if m != (mac6{}) {
			macToIdx[m] = idx
		}
		for j := 0; j < nodes[idx].NumRadios; j++ {
			m = nodes[idx].Radios[j].MAC
			if m != (mac6{}) {
				macToIdx[m] = idx
			}
		}
	}
	adj := make(map[int][]int, len(active))
	sharedAP := make(map[mac6]int, len(active))
	connect := func(a, b int) {
		if a == b {
			return
		}
		adj[a] = append(adj[a], b)
		adj[b] = append(adj[b], a)
	}
	for _, idx := range active {
		nd := &nodes[idx]
		if nd.TelemetryStale {
			continue
		}
		for j := 0; j < nd.NumLinks; j++ {
			link := nd.Links[j]
			// AgeMs is nl80211 station inactivity, not the age of this
			// authenticated report. A quiet associated link can be older.
			if link.Flags&(wmproto.LinkBackhaul|wmproto.LinkBidirectional) !=
				wmproto.LinkBackhaul|wmproto.LinkBidirectional ||
				link.Flags&wmproto.LinkApprox != 0 || link.Confidence <= 32 ||
				link.Peer == (mac6{}) {
				continue
			}
			peer := link.Peer
			if pidx, ok := macToIdx[peer]; ok && pidx != idx {
				connect(idx, pidx)
			} else if first, ok := sharedAP[peer]; ok {
				connect(idx, first)
			} else {
				sharedAP[peer] = idx
			}
		}
	}
	// BFS from the first active node.
	visited := make([]bool, len(nodes))
	visited[active[0]] = true
	queue := []int{active[0]}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nb := range adj[cur] {
			if !visited[nb] {
				visited[nb] = true
				queue = append(queue, nb)
			}
		}
	}
	for _, idx := range active {
		if !visited[idx] {
			return false
		}
	}
	return true
}

// bandStats aggregates per-band radio information across all nodes.
type bandStats struct {
	band       uint8
	nodeCount  int
	channels   []uint16 // distinct, sorted ascending, channel 0 excluded
	utilSum    int
	radioCount int
	nodeSeen   map[int]bool // node indices already counted
	channelSet map[uint16]bool
	// channelNodes tracks distinct nodes per channel for conflict detection.
	channelNodes map[uint16]map[int]bool
}

// controllerStatusJSON is the controller's whole view: every node it has
// heard, its radios, links and position, pairwise GPS distances, topology,
// environment, transport diagnostics and the plan.
func controllerStatusJSON(self wmproto.NodeID, network wmproto.NetworkID, nodes []controller.Node, configured int, rttUS map[wmproto.NodeID]int64, feat transport.Features, now, started time.Time, met *ctrlMetrics, nrtt map[wmproto.NodeID]*nodeRTTBuf, kst *kstackMetrics, hub *eventHubState) []byte {
	// --- pre-pass: compute summary stats ---
	var activeNodes, staleNodes, totalLinks, backhaulLinks, mloRadios, gpsFixes int64
	for i := range nodes {
		nd := &nodes[i]
		if nd.Stale {
			staleNodes++
		} else {
			activeNodes++
		}
		totalLinks += int64(nd.NumLinks)
		for j := 0; j < nd.NumLinks; j++ {
			if nd.Links[j].Flags&wmproto.LinkBackhaul != 0 {
				backhaulLinks++
			}
		}
		for j := 0; j < nd.NumRadios; j++ {
			if nd.Radios[j].Flags&wmproto.RadioMLO != 0 {
				mloRadios++
			}
		}
		if nd.HasPosition && nd.Position.Valid() {
			gpsFixes++
		}
	}

	// --- pre-pass: band stats for environment ---
	bandMap := map[uint8]*bandStats{} // band code -> stats
	for i := range nodes {
		nd := &nodes[i]
		for j := 0; j < nd.NumRadios; j++ {
			r := nd.Radios[j]
			bs, ok := bandMap[r.Band]
			if !ok {
				bs = &bandStats{
					band:         r.Band,
					nodeSeen:     map[int]bool{},
					channelSet:   map[uint16]bool{},
					channelNodes: map[uint16]map[int]bool{},
				}
				bandMap[r.Band] = bs
			}
			if !bs.nodeSeen[i] {
				bs.nodeSeen[i] = true
				bs.nodeCount++
			}
			if r.Channel != 0 && !bs.channelSet[r.Channel] {
				bs.channelSet[r.Channel] = true
			}
			if r.Channel != 0 {
				if bs.channelNodes[r.Channel] == nil {
					bs.channelNodes[r.Channel] = map[int]bool{}
				}
				bs.channelNodes[r.Channel][i] = true
			}
			bs.utilSum += int(r.Utilization)
			bs.radioCount++
		}
	}
	// Sorted band codes for deterministic output.
	bandCodes := make([]uint8, 0, len(bandMap))
	for code := range bandMap {
		bandCodes = append(bandCodes, code)
	}
	sort.Slice(bandCodes, func(i, j int) bool { return bandCodes[i] < bandCodes[j] })
	// Build sorted channel lists.
	for _, bs := range bandMap {
		bs.channels = make([]uint16, 0, len(bs.channelSet))
		for ch := range bs.channelSet {
			bs.channels = append(bs.channels, ch)
		}
		sort.Slice(bs.channels, func(i, j int) bool { return bs.channels[i] < bs.channels[j] })
	}
	// Count channel conflicts: pairs of distinct nodes sharing the same channel
	// on the same band. A node with two radios on the same channel counts once.
	var channelConflicts int64
	for _, bs := range bandMap {
		for _, nodeSet := range bs.channelNodes {
			n := len(nodeSet)
			if n > 1 {
				channelConflicts += int64(n * (n - 1) / 2)
			}
		}
	}

	w := &jsonWriter{}
	w.open("", '{')
	statusHeader(w, "controller", self, network, now, started)
	w.num("agents_configured", int64(configured))

	// --- summary stats ---
	w.num("active_nodes", activeNodes)
	w.num("stale_nodes", staleNodes)
	w.num("total_links", totalLinks)
	w.num("backhaul_links", backhaulLinks)
	w.num("mlo_radios", mloRadios)
	w.num("gps_fixes", gpsFixes)

	w.open("nodes", '[')
	for i := range nodes {
		nd := &nodes[i]
		w.open("", '{')
		w.hex("id", nd.ID[:])
		w.hex("boot", nd.Boot[:])
		w.num("sequence", int64(nd.Sequence))
		w.flag("stale", nd.Stale)
		w.flag("telemetry_stale", nd.TelemetryStale)
		w.num("age_s", int64(now.Sub(nd.LastSeen).Seconds()))
		w.num("reports", int64(nd.Reports))
		w.num("report_age_s", int64(now.Sub(nd.LastReport).Seconds()))
		writeRadios(w, nd.Radios[:nd.NumRadios], nil)
		writeLinks(w, nd.Links[:nd.NumLinks])
		writePosition(w, nd.HasPosition, nd.Position)
		if rtt, ok := rttUS[nd.ID]; ok && rtt > 0 && !nd.Stale {
			w.num("rtt_us", rtt)
		}
		if nrtt != nil {
			if nr, ok := nrtt[nd.ID]; ok && nr.count > 0 {
				p := ringPercentiles(nr.buf[:], nr.count)
				w.open("rtt_ns", '{')
				w.unum("p50", p.p50)
				w.unum("p95", p.p95)
				w.close('}')
			}
		}
		w.close('}')
	}
	w.close(']')
	w.open("distances", '[')
	for i := range nodes {
		for j := i + 1; j < len(nodes); j++ {
			a, b := &nodes[i], &nodes[j]
			if !a.HasPosition || !b.HasPosition || !a.Position.Valid() || !b.Position.Valid() {
				continue
			}
			w.open("", '{')
			w.hex("a", a.ID[:])
			w.hex("b", b.ID[:])
			w.float("meters", gnss.Distance(
				gnss.Fix{Lat: a.Position.LatDeg(), Lon: a.Position.LonDeg(), Valid: true},
				gnss.Fix{Lat: b.Position.LatDeg(), Lon: b.Position.LonDeg(), Valid: true}), 1)
			w.close('}')
		}
	}
	w.close(']')

	// --- topology ---
	w.open("topology", '{')
	w.open("edges", '[')
	for i := range nodes {
		nd := &nodes[i]
		for j := 0; j < nd.NumLinks; j++ {
			l := nd.Links[j]
			w.open("", '{')
			w.hex("node_id", nd.ID[:])
			w.hex("peer_mac", l.Peer[:])
			w.num("radio", int64(l.LocalRadio))
			w.num("rssi_dbm", int64(l.RSSI))
			w.flag("backhaul", l.Flags&wmproto.LinkBackhaul != 0)
			w.flag("bidirectional", l.Flags&wmproto.LinkBidirectional != 0)
			w.flag("mlo", l.Flags&wmproto.LinkMLO != 0)
			w.flag("approximate", l.Flags&wmproto.LinkApprox != 0)
			w.flag("anomaly", l.Flags&wmproto.LinkAnomaly != 0)
			w.flag("degrading", l.Flags&wmproto.LinkDegrading != 0)
			w.close('}')
		}
	}
	w.close(']')
	w.flag("mesh_connected", meshConnected(nodes))
	w.str("mesh_connected_basis", "fresh_bidirectional_backhaul_reports")
	w.num("stale_count", staleNodes)
	w.num("active_count", activeNodes)
	w.close('}')

	// --- environment ---
	w.open("environment", '{')
	w.open("bands", '[')
	for _, code := range bandCodes {
		bs := bandMap[code]
		w.open("", '{')
		w.num("band_code", int64(bs.band))
		if label := radioBandName(bs.band); label != "" {
			w.str("band", label)
		}
		w.num("nodes", int64(bs.nodeCount))
		w.open("channels", '[')
		for _, ch := range bs.channels {
			w.item(int64(ch))
		}
		w.close(']')
		var avgUtil int64
		if bs.radioCount > 0 {
			avgUtil = int64(bs.utilSum / bs.radioCount)
		}
		w.num("avg_utilization", avgUtil)
		w.close('}')
	}
	w.close(']')
	w.num("channel_conflicts", channelConflicts)
	w.close('}')

	plan := planFor(nodes)
	w.open("plan", '{')
	w.open("channels", '[')
	for _, d := range plan.Channels {
		w.open("", '{')
		w.hex("node", d.Node[:])
		w.num("radio", int64(d.Index))
		w.num("band_code", int64(d.Band))
		w.num("from", int64(d.From))
		w.num("to", int64(d.To))
		w.close('}')
	}
	w.close(']')
	w.open("heals", '[')
	for _, h := range plan.Heals {
		w.open("", '{')
		w.hex("node", h.Node[:])
		w.str("kind", h.Kind.String())
		w.str("reason", h.Reason)
		w.close('}')
	}
	w.close(']')
	w.close('}')
	writeTransportFeat(w, feat)
	writeMetrics(w, met, "controller", now, nrtt)
	writeKernelStackStatus(w, kst, hub)
	writeQSDKTDMAStatus(w)
	w.close('}')
	return append(w.b, '\n')
}

func writeRateDetails(w *jsonWriter, key string, d nl80211.RateDetails) {
	if d == (nl80211.RateDetails{}) {
		return
	}
	w.open(key, '{')
	if d.Mode != "" {
		w.str("mode", d.Mode)
	}
	if d.MCS != nil {
		w.num("mcs", int64(*d.MCS))
	}
	if d.NSS != 0 {
		w.num("nss", int64(d.NSS))
	}
	if d.WidthMHz != 0 {
		w.num("width_mhz", int64(d.WidthMHz))
	}
	if d.GuardNS != 0 {
		w.num("guard_interval_ns", int64(d.GuardNS))
	}
	if d.Noncontiguous {
		w.flag("noncontiguous", true)
	}
	w.close('}')
}

// linkTelemetry holds per-station counters from nl80211 that are too heavy for
// the wire protocol but valuable in the local status file.
type linkTelemetry struct {
	Interface           string
	Ifindex             int
	NativeRate          *peerstats.Rates
	TXPHY, RXPHY        nl80211.RateDetails
	Peer                [6]byte
	LocalRadio          uint8
	SignalDBm           int8
	TxMbps              float64
	RxMbps              float64
	TxBytes             uint64
	RxBytes             uint64
	TxBytesBits         uint8
	RxBytesBits         uint8
	HaveSignal          bool
	HaveTxRate          bool
	HaveRxRate          bool
	HaveTxPackets       bool
	HaveTxRetries       bool
	HaveTxFailed        bool
	HaveTxBytes         bool
	HaveRxBytes         bool
	HaveTxDuration      bool
	HaveRxDuration      bool
	TxDurationUs        uint64
	RxDurationUs        uint64
	ModelSampleComplete bool
	TxPackets           uint32
	RxPackets           uint32
	TxRetries           uint32
	TxFailed            uint32
	InactiveMs          uint32
}

// surveyInfo holds channel utilisation data from nl80211 survey results.
type surveyInfo struct {
	FreqMHz  uint32
	NoiseDBm int8
	ActiveMs uint64
	BusyMs   uint64
}

// ifaceCoalesce pairs an interface name with its ethtool coalesce result.
type ifaceCoalesce struct {
	Name     string
	Coalesce transport.EthtoolCoalesce
}

// This record describes only the current masked sample. It is never an input
// to healthFlags, path selection, or the ordinary student update.
type missingCounterAdvisory struct {
	Source               string `json:"source"`
	Class                uint8  `json:"class"`
	FloorSource          string `json:"floor_source"`
	RawStudentClass      uint8  `json:"raw_student_class"`
	VisibleSeverityFloor uint8  `json:"visible_severity_floor"`
	VisibleRuleBits      uint8  `json:"visible_rule_bits"`
	MissingSamples       uint8  `json:"missing_samples"`
	AgeMS                int64  `json:"age_since_training_ms"`
}

type currentRuleLinkStatus struct {
	advisory *missingCounterAdvisory
	radio    uint8
	peer     [6]byte
	iface    string
	at       time.Time
	stats    predict.RuleStudentStats
}

// agentStatus is what a leaf knows about itself.
type agentStatus struct {
	CurrentRuleShadow    []currentRuleLinkStatus
	Self                 wmproto.NodeID
	Network              wmproto.NetworkID
	Controller           wmproto.NodeID
	Boot                 wmproto.BootID
	ControllerAlive      bool
	Radios               []wmproto.RadioRecord
	RadioIdents          []radioIdent // aligned with Radios by position
	Links                []wmproto.LinkRecord
	LinkTelemetry        []linkTelemetry
	Surveys              []surveyInfo
	HasPosition          bool
	Position             wmproto.PositionRecord
	BackhaulWanted       bool
	BackhaulUp           bool
	BackhaulSSID         string
	BackhaulIface        string
	BackhaulPath         string // "mlo", "single", or "" while disconnected
	MLOConfigured        bool
	MLOLinks             int
	MLOActive            []string
	MLOPrimary           string
	MLOStandbyConfigured bool
	MLOStandbyReady      bool
	MLOStandbyAgeMs      int64 // -1 means no current link has been confirmed
	UplinkManaged        bool
	UplinkBridge         string
	UplinkWired          string
	UplinkMesh           string
	UplinkSelected       string
	RouteManaged         bool
	RouteAddress         string
	RouteGateway         string
	RouteMLO             string
	RouteSingle          string
	RouteSelected        string
	TransportIfaces      int
	TransportFeat        transport.Features
	RTTUS                int64  // most recent control-plane RTT in microseconds
	RxTsSource           string // "kernel_sw" or "user"
	TxTsSource           string // "user" (kernel TX timestamps not used)
	Coalesce             []ifaceCoalesce
}

func agentStatusJSON(s agentStatus, now, started time.Time, met *ctrlMetrics, kst *kstackMetrics, hub *eventHubState) []byte {
	w := &jsonWriter{}
	w.open("", '{')
	statusHeader(w, "agent", s.Self, s.Network, now, started)
	w.hex("boot", s.Boot[:])
	w.open("controller", '{')
	w.hex("id", s.Controller[:])
	w.flag("alive", s.ControllerAlive)
	w.close('}')
	if s.CurrentRuleShadow != nil {
		w.open("current_rule_shadow", '[')
		for _, link := range s.CurrentRuleShadow {
			w.open("", '{')
			w.num("rule_student_version", predict.RuleStudentVersion)
			w.num("radio", int64(link.radio))
			w.hex("peer", link.peer[:])
			w.str("interface", link.iface)
			w.num("observed_unix_ms", link.at.UnixMilli())
			if a := link.advisory; a != nil {
				w.open("advisory_missing_counter_fallback", '{')
				w.str("source", a.Source)
				w.num("class", int64(a.Class))
				w.str("floor_source", a.FloorSource)
				w.num("raw_student_class", int64(a.RawStudentClass))
				w.num("visible_severity_floor", int64(a.VisibleSeverityFloor))
				w.num("visible_rule_bits", int64(a.VisibleRuleBits))
				w.num("missing_samples", int64(a.MissingSamples))
				w.num("age_since_training_ms", a.AgeMS)
				w.close('}')
				w.close('}')
				continue
			}
			w.num("frozen_class", int64(link.stats.LastFrozen))
			w.num("preupdate_student_class", int64(link.stats.LastStudent))
			w.num("teacher_class", int64(link.stats.LastTeacher))
			w.unum("updates", link.stats.Updates)
			w.open("by_teacher_class", '[')
			for k, n := range link.stats.Examples {
				w.open("", '{')
				w.num("class", int64(k))
				w.unum("examples", n)
				w.unum("frozen_errors", link.stats.FrozenErrors[k])
				w.unum("preupdate_student_errors", link.stats.StudentErrors[k])
				w.close('}')
			}
			w.close(']')
			w.close('}')
		}
		w.close(']')
	}
	w.open("backhaul", '{')
	w.flag("managed", s.BackhaulWanted)
	if s.BackhaulWanted {
		w.flag("up", s.BackhaulUp)
		w.str("ssid", s.BackhaulSSID)
		w.str("interface", s.BackhaulIface)
		w.str("selected_path", s.BackhaulPath)
		if s.MLOConfigured {
			w.open("mlo", '{')
			w.num("configured_links", int64(s.MLOLinks))
			w.num("active_links", int64(len(s.MLOActive)))
			w.flag("degraded", s.BackhaulPath == "mlo" && len(s.MLOActive) < s.MLOLinks)
			w.str("primary_interface", s.MLOPrimary)
			w.open("standby", '{')
			w.flag("configured", s.MLOStandbyConfigured)
			w.flag("ready", s.MLOStandbyReady)
			w.num("last_confirmed_age_ms", s.MLOStandbyAgeMs)
			w.close('}')
			w.open("active_interfaces", '[')
			for _, iface := range s.MLOActive {
				w.strItem(iface)
			}
			w.close(']')
			w.close('}')
		}
	}
	w.close('}')
	w.open("uplink", '{')
	w.flag("managed", s.UplinkManaged)
	if s.UplinkManaged {
		w.str("bridge", s.UplinkBridge)
		w.str("wired_interface", s.UplinkWired)
		w.str("mesh_interface", s.UplinkMesh)
		w.str("selected", s.UplinkSelected)
	}
	w.close('}')
	w.open("backhaul_route", '{')
	w.flag("managed", s.RouteManaged)
	if s.RouteManaged {
		w.str("address", s.RouteAddress)
		w.str("gateway", s.RouteGateway)
		w.str("mlo_interface", s.RouteMLO)
		w.str("single_interface", s.RouteSingle)
		w.str("selected", s.RouteSelected)
	}
	w.close('}')
	writeRadios(w, s.Radios, s.RadioIdents)
	writeLinks(w, s.Links)
	writeLinkTelemetry(w, s.LinkTelemetry)
	writeSurveys(w, s.Surveys)
	writeTransport(w, s)
	writePosition(w, s.HasPosition, s.Position)
	writeMetrics(w, met, "agent", now, nil)
	writeKernelStackStatus(w, kst, hub)
	writeQSDKTDMAStatus(w)
	w.close('}')
	return append(w.b, '\n')
}

// --- control-plane metrics types and helpers (portable: no build tag) ---

// ctrlMetrics tracks control-plane performance counters for the status JSON.
// All fields are updated from the single-threaded event loop, so no
// synchronization is needed. Counter increments and timestamp captures are the
// only operations on the hot path.
type ctrlMetrics struct {
	// Frame counters
	TxFrames uint64
	RxFrames uint64
	TxBytes  uint64
	RxBytes  uint64

	// Per-message-type counters
	AnnouncesSent     uint64
	AnnouncesRecv     uint64
	RepeatedAnnounces uint64
	QueriesSent       uint64
	QueriesRecv       uint64
	ReportsSent       uint64
	ReportsRecv       uint64
	AcksSent          uint64
	AcksRecv          uint64

	// Error counters
	DecodeErrors uint64
	AuthFailures uint64
	Truncated    uint64

	// Latency ring buffers (nanoseconds)
	AnnounceToQueryNs [64]uint64 // controller: Announce recv → Query send
	AnnToQueryIdx     int
	AnnToQueryN       int        // entries filled (up to 64)
	FullRoundTripNs   [64]uint64 // controller: Announce recv → Ack send
	FullRTIdx         int
	FullRTN           int
	QueryToReportNs   [64]uint64 // agent: Query recv → Report send
	QToRIdx           int
	QToRN             int

	// Exchange success rate
	ExchangesStarted  uint64
	ExchangesComplete uint64

	// Timing
	LastRxAt  time.Time
	LastTxAt  time.Time
	StartedAt time.Time
}

func (m *ctrlMetrics) recordAnnToQuery(ns int64) {
	if ns > 0 {
		m.AnnounceToQueryNs[m.AnnToQueryIdx%64] = uint64(ns)
		m.AnnToQueryIdx++
		if m.AnnToQueryN < 64 {
			m.AnnToQueryN++
		}
	}
}

func (m *ctrlMetrics) recordFullRTT(ns int64) {
	if ns > 0 {
		m.FullRoundTripNs[m.FullRTIdx%64] = uint64(ns)
		m.FullRTIdx++
		if m.FullRTN < 64 {
			m.FullRTN++
		}
	}
}

func (m *ctrlMetrics) recordQueryToReport(ns int64) {
	if ns > 0 {
		m.QueryToReportNs[m.QToRIdx%64] = uint64(ns)
		m.QToRIdx++
		if m.QToRN < 64 {
			m.QToRN++
		}
	}
}

// nodeRTTBuf tracks the last 16 query→report round-trip times for one node.
type nodeRTTBuf struct {
	buf   [16]uint64
	idx   int
	count int
}

func (r *nodeRTTBuf) add(ns uint64) {
	r.buf[r.idx%16] = ns
	r.idx++
	if r.count < 16 {
		r.count++
	}
}

// pctResult holds percentile values computed from a latency ring buffer.
type pctResult struct{ p50, p95, p99 uint64 }

// ringPercentiles sorts the filled prefix of a latency ring buffer and returns
// p50/p95/p99. Only the first n entries of ring are used; zero values in that
// range are included. It uses sort.Slice (the ring is at most 64 entries, and
// this runs on the cold status-write path).
func ringPercentiles(ring []uint64, n int) pctResult {
	if n <= 0 {
		return pctResult{}
	}
	if n > len(ring) {
		n = len(ring)
	}
	var tmp [64]uint64
	copy(tmp[:n], ring[:n])
	sort.Slice(tmp[:n], func(i, j int) bool { return tmp[i] < tmp[j] })
	pct := func(p float64) uint64 {
		idx := int(p/100.0*float64(n-1) + 0.5)
		if idx >= n {
			idx = n - 1
		}
		return tmp[idx]
	}
	return pctResult{p50: pct(50), p95: pct(95), p99: pct(99)}
}

// writeMetrics emits the "metrics" JSON object for a controller or agent
// status document. If met is nil the section is omitted entirely.
func writeMetrics(w *jsonWriter, met *ctrlMetrics, role string, now time.Time, nrtt map[wmproto.NodeID]*nodeRTTBuf) {
	if met == nil {
		return
	}
	w.open("metrics", '{')
	w.unum("tx_frames", met.TxFrames)
	w.unum("rx_frames", met.RxFrames)
	w.unum("tx_bytes", met.TxBytes)
	w.unum("rx_bytes", met.RxBytes)
	w.unum("announces_sent", met.AnnouncesSent)
	w.unum("announces_recv", met.AnnouncesRecv)
	if role == "controller" {
		w.unum("announces_repeated", met.RepeatedAnnounces)
	}
	w.unum("queries_sent", met.QueriesSent)
	w.unum("queries_recv", met.QueriesRecv)
	w.unum("reports_sent", met.ReportsSent)
	w.unum("reports_recv", met.ReportsRecv)
	w.unum("acks_sent", met.AcksSent)
	w.unum("acks_recv", met.AcksRecv)
	w.unum("decode_errors", met.DecodeErrors)
	w.unum("auth_failures", met.AuthFailures)
	w.unum("truncated", met.Truncated)
	w.unum("exchanges_started", met.ExchangesStarted)
	w.unum("exchanges_complete", met.ExchangesComplete)
	if met.ExchangesStarted > 0 {
		w.float("exchange_success_pct", float64(met.ExchangesComplete)/float64(met.ExchangesStarted)*100, 1)
	} else {
		w.float("exchange_success_pct", 0, 1)
	}
	w.open("latency_ns", '{')
	if role == "controller" {
		a2q := ringPercentiles(met.AnnounceToQueryNs[:], met.AnnToQueryN)
		w.unum("announce_to_query_p50", a2q.p50)
		w.unum("announce_to_query_p95", a2q.p95)
		w.unum("announce_to_query_p99", a2q.p99)
		rtt := ringPercentiles(met.FullRoundTripNs[:], met.FullRTN)
		w.unum("full_rtt_p50", rtt.p50)
		w.unum("full_rtt_p95", rtt.p95)
		w.unum("full_rtt_p99", rtt.p99)
	} else {
		q2r := ringPercentiles(met.QueryToReportNs[:], met.QToRN)
		w.unum("query_to_report_p50", q2r.p50)
		w.unum("query_to_report_p95", q2r.p95)
	}
	w.close('}')
	uptime := now.Sub(met.StartedAt).Seconds()
	w.num("uptime_s", int64(uptime))
	if uptime > 0 {
		w.float("frames_per_sec", float64(met.TxFrames+met.RxFrames)/uptime, 1)
	} else {
		w.float("frames_per_sec", 0, 1)
	}
	w.close('}')
}

// writeKernelStackStatus emits the "kernel_stack" JSON section describing the
// kernel-stack subsystem state. Its stable summary comes first: "steering"
// {available, enabled, sent} and "vendor_ie" {injected}. The detailed
// breakdown follows: nl80211 events, hostapd listener, vendor IE, steering
// (phase 1) and TPACKET_V3 ring, CMD_FRAME, vendor cmd, chardev, wmeshgenl
// (phase 2). If either argument is nil the section is omitted.
func writeKernelStackStatus(w *jsonWriter, m *kstackMetrics, hub *eventHubState) {
	if m == nil || hub == nil {
		return
	}
	w.open("kernel_stack", '{')

	// --- stable summary ---
	w.open("steering", '{')
	// Steering reaches stations through hostapd control sockets, so it is
	// available only when the hostapd listener found at least one.
	w.flag("available", len(hub.HostapdInterfaces) > 0)
	enabled := hub.SteeringRequested && len(hub.SteeringInterfaces) > 0
	w.flag("enabled", enabled)
	w.flag("opt_in_requested", hub.SteeringRequested)
	mode := "disabled"
	if enabled {
		mode = "measured_neighbor_discovery"
	} else if hub.SteeringRequested {
		mode = "waiting_for_fronthaul_interfaces"
	}
	w.str("client_roaming", mode)
	w.open("fronthaul_interfaces", '[')
	for _, name := range hub.SteeringInterfaces {
		w.strItem(name)
	}
	w.close(']')
	w.unum("evaluations", nonNeg(m.SteeringEvaluations.Load()))
	w.unum("evaluation_errors", nonNeg(m.SteeringEvaluationErrors.Load()))
	// HealRelocate has no target. Backhaul moves require the independently
	// verified parent-trial command, never a targetless BTM request.
	w.str("backhaul_relocation", "deferred_to_verified_parent_trial")
	w.unum("sent", nonNeg(m.SteeringSent.Load()))
	w.unum("responses_observed", nonNeg(m.BTMResponses.Load()))
	w.unum("accepted_observed", nonNeg(m.BTMAccepts.Load()))
	w.unum("rejected_observed", nonNeg(m.BTMRejects.Load()))
	w.close('}')
	w.open("vendor_ie", '{')
	w.unum("injected", nonNeg(m.VendorIEInjected.Load()))
	w.close('}')

	// --- phase 1 ---
	w.open("phase1", '{')

	w.open("nl80211Events", '{')
	w.flag("enabled", hub.NL80211Open)
	w.open("groups", '[')
	for _, g := range hub.NL80211Groups {
		w.strItem(g)
	}
	w.close(']')
	w.num("eventsReceived", m.NL80211Events.Load())
	w.close('}')

	w.open("hostapdListener", '{')
	w.flag("enabled", len(hub.HostapdInterfaces) > 0)
	w.open("interfaces", '[')
	for _, iface := range hub.HostapdInterfaces {
		w.strItem(iface)
	}
	w.close(']')
	w.num("staConnects", m.StaConnects.Load())
	w.num("staDisconnects", m.StaDisconnects.Load())
	w.num("csaEvents", m.CSAEvents.Load())
	w.num("dfsEvents", m.DFSEvents.Load())
	w.close('}')

	w.open("vendorIE", '{')
	w.flag("injected", hub.VendorIECount > 0)
	w.num("interfaces", int64(hub.VendorIECount))
	w.str("role", hub.VendorIERole)
	w.str("oui", "03:57:4d")
	w.close('}')

	w.open("steering", '{')
	// Steering is a userspace-only capability; available whenever the daemon runs.
	w.flag("available", true)
	w.num("requestsSent", m.SteeringSent.Load())
	w.num("responsesObserved", m.BTMResponses.Load())
	w.num("acceptedObserved", m.BTMAccepts.Load())
	w.num("rejectedObserved", m.BTMRejects.Load())
	w.close('}')

	w.close('}') // phase1

	// --- phase 2 ---
	w.open("phase2", '{')

	w.open("tpacketRing", '{')
	// TPACKET_V3 ring is a userspace-only capability; available on any Linux kernel.
	w.flag("available", true)
	w.flag("enabled", false)
	w.close('}')

	w.open("cmdFrame", '{')
	// CMD_FRAME is a userspace-only capability via nl80211.
	w.flag("available", true)
	w.num("framesSent", m.CmdFramesSent.Load())
	w.close('}')

	w.open("vendorCmd", '{')
	// Vendor commands are a userspace-only capability via nl80211.
	w.flag("available", true)
	w.num("requestsSent", m.VendorCmdsSent.Load())
	w.close('}')

	w.open("chardev", '{')
	w.flag("available", hub.ChardevAvailable)
	w.str("path", "/dev/wmesh")
	w.close('}')

	w.open("wmeshGenl", '{')
	w.flag("available", hub.WmeshGenlAvailable)
	w.str("family", "WMESH")
	w.close('}')

	w.close('}') // phase2

	w.close('}') // kernel_stack
}

func nonNeg(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

// writeStatusFile replaces path atomically so a reader never sees half a document.
func writeStatusFile(path string, doc []byte) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, doc, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}
