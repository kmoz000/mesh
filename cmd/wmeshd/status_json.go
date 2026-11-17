package main

import (
	"os"
	"strconv"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/gnss"
	"wantasticmesh/internal/radio"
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

func (w *jsonWriter) str(k, v string)       { w.key(k); w.b = appendJSONString(w.b, v) }
func (w *jsonWriter) num(k string, v int64) { w.key(k); w.b = strconv.AppendInt(w.b, v, 10) }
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

func writeRadios(w *jsonWriter, radios []wmproto.RadioRecord) {
	w.open("radios", '[')
	for _, r := range radios {
		w.open("", '{')
		w.num("index", int64(r.Index))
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

// planFor runs the coordination and self-heal engine on the live graph. The
// controller only computes; each agent would apply its own directives.
func planFor(nodes []controller.Node) coord.Plan {
	states := make([]coord.NodeState, 0, len(nodes))
	for i := range nodes {
		nd := &nodes[i]
		radios := make([]coord.Radio, 0, nd.NumRadios)
		hasBHRadio := false
		for j := 0; j < nd.NumRadios; j++ {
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
		for j := 0; j < nd.NumLinks; j++ {
			l := nd.Links[j]
			if l.Flags&wmproto.LinkBackhaul != 0 {
				hasBHLink = true
				if bestDBm == 0 || l.RSSI > bestDBm {
					bestDBm = l.RSSI
				}
			}
		}
		states = append(states, coord.NodeState{
			ID: nd.ID, Radios: radios, Stale: nd.Stale,
			HasBackhaulRadio: hasBHRadio, HasBackhaulLink: hasBHLink, BackhaulDBm: bestDBm,
		})
	}
	return coord.Engine{WeakBackhaulDBm: -75}.Tick(states, coord.AllAdjacent{})
}

// controllerStatusJSON is the controller's whole view: every node it has
// heard, its radios, links and position, pairwise GPS distances and the plan.
func controllerStatusJSON(self wmproto.NodeID, network wmproto.NetworkID, nodes []controller.Node, configured int, now, started time.Time) []byte {
	w := &jsonWriter{}
	w.open("", '{')
	statusHeader(w, "controller", self, network, now, started)
	w.num("agents_configured", int64(configured))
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
		writeRadios(w, nd.Radios[:nd.NumRadios])
		writeLinks(w, nd.Links[:nd.NumLinks])
		writePosition(w, nd.HasPosition, nd.Position)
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
	w.close('}')
	return append(w.b, '\n')
}

// agentStatus is what a leaf knows about itself.
type agentStatus struct {
	Self            wmproto.NodeID
	Network         wmproto.NetworkID
	Controller      wmproto.NodeID
	Boot            wmproto.BootID
	ControllerAlive bool
	Radios          []wmproto.RadioRecord
	Links           []wmproto.LinkRecord
	HasPosition     bool
	Position        wmproto.PositionRecord
	BackhaulWanted  bool
	BackhaulUp      bool
	BackhaulSSID    string
	BackhaulIface   string
}

func agentStatusJSON(s agentStatus, now, started time.Time) []byte {
	w := &jsonWriter{}
	w.open("", '{')
	statusHeader(w, "agent", s.Self, s.Network, now, started)
	w.hex("boot", s.Boot[:])
	w.open("controller", '{')
	w.hex("id", s.Controller[:])
	w.flag("alive", s.ControllerAlive)
	w.close('}')
	w.open("backhaul", '{')
	w.flag("managed", s.BackhaulWanted)
	if s.BackhaulWanted {
		w.flag("up", s.BackhaulUp)
		w.str("ssid", s.BackhaulSSID)
		w.str("interface", s.BackhaulIface)
	}
	w.close('}')
	writeRadios(w, s.Radios)
	writeLinks(w, s.Links)
	writePosition(w, s.HasPosition, s.Position)
	w.close('}')
	return append(w.b, '\n')
}

// writeStatusFile replaces path atomically so a reader never sees half a document.
func writeStatusFile(path string, doc []byte) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, doc, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}
