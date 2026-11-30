// mac-rf-fixture scores two frozen assets using a sanitized CoreWLAN and gateway trace.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"

	"wantasticmesh/internal/predict"
)

type sample struct {
	Start float64 `json:"start_ms"`
	End   float64 `json:"end_ms"`
	RSSI  int8    `json:"rssi_dbm"`
	TX    float64 `json:"tx_phy_mbps"`
}

type ping struct {
	Seq  int      `json:"seq"`
	Send float64  `json:"send_ms"`
	Done float64  `json:"send_done_ms"`
	RTT  *float64 `json:"rtt_ms"`
}

type trace struct {
	Seconds      int
	Interval     int  `json:"probe_interval_ms"`
	Deadline     int  `json:"probe_deadline_ms"`
	Bound        bool `json:"source_and_interface_bound"`
	Route        bool `json:"local_gateway_route_verified_start_end"`
	ChannelRoute bool `json:"same_channel_and_gateway_route_each_rf_read"`
	Separate     bool `json:"t2_management_routes_distinct"`
	RF           []sample
	ICMP         []ping
}

type tally struct {
	Classes          [3]int `json:"classes"`
	Abstentions      int    `json:"abstentions"`
	PositiveLabels   int    `json:"positive_labels"`
	QuietLabels      int    `json:"quiet_labels"`
	Censored         int    `json:"censored"`
	EligibleAlerts   int    `json:"eligible_alerts"`
	AlertsOnQuiet    int    `json:"alerts_on_quiet"`
	AlertsOnPositive int    `json:"alerts_on_positive"`
}

type outage struct{ start, recovered float64 }

type service struct {
	events     []outage
	unreliable []float64
	received   int
	maxSendLag float64
}

func serviceEvents(t trace) (service, error) {
	var s service
	if !t.Bound || !t.Route || !t.ChannelRoute || !t.Separate || t.Interval != 100 || t.Deadline != 80 ||
		len(t.ICMP) != t.Seconds*10 || len(t.RF) != t.Seconds/2 || len(t.ICMP) < 3 {
		return s, errors.New("incomplete trace or inconsistent collection settings")
	}
	missed := 0
	for i, p := range t.ICMP {
		if p.Seq != i || p.Send < 0 || p.Done < p.Send || i > 0 && t.ICMP[i-1].Send >= p.Send {
			return s, errors.New("invalid ICMP timing or ordering")
		}
		lag := math.Abs(p.Send - float64(i)*100)
		s.maxSendLag = math.Max(s.maxSendLag, lag)
		if lag > 25 || p.Done-p.Send > 5 {
			s.unreliable = append(s.unreliable, p.Send)
		}
		if p.RTT == nil {
			missed++
			continue
		}
		if *p.RTT < 0 || *p.RTT > float64(t.Deadline) {
			return s, errors.New("invalid per-probe RTT")
		}
		s.received++
		if missed >= 3 {
			s.events = append(s.events, outage{t.ICMP[i-missed].Send, p.Send + *p.RTT})
		}
		missed = 0
	}
	if missed >= 3 {
		s.events = append(s.events, outage{t.ICMP[len(t.ICMP)-missed].Send, math.Inf(1)})
	}
	return s, nil
}

// Require the full acquisition interval to agree on the label. Nearby events,
// probe scheduler gaps, and incomplete lookahead censor the row.
func label(t trace, s service, r sample) (positive, eligible bool) {
	if r.Start < t.ICMP[0].Send || r.End+12000 > t.ICMP[len(t.ICMP)-1].Send {
		return false, false
	}
	for _, gap := range s.unreliable {
		if gap >= r.Start-2000 && gap <= r.End+12000 {
			return false, false
		}
	}
	for _, e := range s.events {
		if e.start > r.End+12000 || e.recovered < r.Start-2000 {
			continue
		}
		if e.start >= r.End+2000 && e.start <= r.Start+10000 {
			positive = true
			continue
		}
		if e.start >= r.Start-2000 || e.recovered >= r.Start && e.start <= r.End {
			return false, false
		}
	}
	return positive, true
}

func add(t *tally, class, last int, positive, eligible bool) {
	if class < 0 {
		t.Abstentions++
		return
	}
	t.Classes[class]++
	if !eligible {
		t.Censored++
		return
	}
	if positive {
		t.PositiveLabels++
	} else {
		t.QuietLabels++
	}
	if class == 2 && last == 2 {
		t.EligibleAlerts++
		if positive {
			t.AlertsOnPositive++
		} else {
			t.AlertsOnQuiet++
		}
	}
}

func run() error {
	if len(os.Args) != 3 {
		return errors.New("usage: mac-rf-fixture trace.json fixture.bundle")
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		return err
	}
	var t trace
	if err = json.Unmarshal(raw, &t); err != nil {
		return err
	}
	s, err := serviceEvents(t)
	if err != nil {
		return err
	}
	fixtureBundle, err := predict.LoadModelBundle(os.Args[2])
	if err != nil {
		return err
	}
	fix, err := predict.DecodeV2Shadow(fixtureBundle)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", fix.WeightsSHA256) != "043357613134f3275cd79afa7ec066a59be041556b9a2c6f473f0c89c80c40c6" {
		return errors.New("unexpected frozen RSSI fixture")
	}
	for _, w := range fix.W1 {
		for j := 1; j < len(w); j++ {
			if w[j] != 0 {
				return errors.New("fixture depends on non-RSSI input")
			}
		}
	}
	baseBundle, err := predict.BuiltinRuleStudentBundle()
	if err != nil {
		return err
	}
	base, err := predict.DecodeV2Shadow(baseBundle)
	if err != nil {
		return err
	}
	var ring []predict.ObservationV2
	var ft, bt tally
	lastFixture := -1
	warmUp := 0
	for i, r := range t.RF {
		if r.End < r.Start || r.RSSI >= 0 || r.RSSI == -128 || r.TX <= 0 ||
			r.TX*10 > math.MaxUint32 || math.Abs(r.TX*10-math.Round(r.TX*10)) > 0.000001 {
			return fmt.Errorf("invalid station sample %d", i)
		}
		var delta uint32
		if i > 0 {
			prev := t.RF[i-1]
			if r.Start < prev.End {
				return errors.New("overlapping RF samples")
			}
			if r.Start-prev.End < 1500 || r.End-prev.Start > 2500 {
				ring = nil
				lastFixture = -1
			}
			delta = uint32(r.End - prev.End)
		}
		obs := predict.ObservationV2{Observation: predict.Observation{RSSI: r.RSSI, DeltaMs: delta}, HasTXRate: true, TXRate100Kbps: uint32(math.Round(r.TX * 10))}
		ring = append(ring, obs)
		if len(ring) > 8 {
			ring = ring[1:]
		}
		if !predict.V2WindowReady(ring) {
			warmUp++
			continue
		}
		f := predict.ExtractV2(ring)
		var lo, hi predict.FeaturesV2
		for j := range lo {
			lo[j] = math.MinInt16
			hi[j] = math.MaxInt16
		}
		lo[0], hi[0] = f[0], f[0]
		lower, upper, err := fix.ClassBounds(lo, hi)
		if err != nil {
			return err
		}
		if lower != upper {
			return errors.New("RSSI alone does not identify every fixture logit")
		}
		c := int(predict.Argmax(lower))
		positive, eligible := label(t, s, r)
		add(&ft, c, lastFixture, positive, eligible)
		// The same WLAN gateway and channel do not identify the AP.
		// No deployed per-peer window is established on a BSSID-redacted trace.
		bt.Abstentions++
		lastFixture = c
	}
	var rtts []float64
	for _, p := range t.ICMP {
		if p.RTT != nil {
			rtts = append(rtts, *p.RTT)
		}
	}
	sort.Float64s(rtts)
	var rtt map[string]float64
	if len(rtts) > 0 {
		q := func(p float64) float64 { return rtts[int(math.Ceil(p*float64(len(rtts))))-1] }
		rtt = map[string]float64{"p50": q(.5), "p95": q(.95), "max": q(1)}
	}
	low, high := t.RF[0].RSSI, t.RF[0].RSSI
	for _, r := range t.RF {
		low, high = min(low, r.RSSI), max(high, r.RSSI)
	}
	report := map[string]any{
		"fixture_full_int16_box_logit_certificates": len(t.RF) - warmUp,
		"rssi_range_dbm": []int{int(low), int(high)},
		"reply_rtt_ms":   rtt,
		"seconds":        t.Seconds,
		"trace_sha256": fmt.Sprintf("%x",
			sha256.Sum256(raw)),
		"rf_samples":              len(t.RF),
		"warmup":                  warmUp,
		"gateway_probes":          len(t.ICMP),
		"replies_by_80ms":         s.received,
		"three_miss_episodes":     len(s.events),
		"probe_scheduler_censors": len(s.unreliable),
		"max_send_lag_ms":         s.maxSendLag,
		"fixture_weights_sha256": fmt.Sprintf("%x",
			fix.WeightsSHA256),
		"shipped_base_weights_sha256": fmt.Sprintf("%x",
			base.WeightsSHA256),
		"fixture":                        ft,
		"shipped_base":                   bt,
		"shipped_base_abstention_reason": "ap_peer_continuity_unverified",
		"target":                         "station_to_local_gateway_icmp_80ms",
		"rf_scope":                       "instantaneous_rssi_only_after_eight_contiguous_station_reads",
	}
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(report)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
