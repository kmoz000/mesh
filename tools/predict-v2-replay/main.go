// Command predict-v2-replay converts a field status capture to the production
// V2 shadow feature schema. An optional verified V2 bundle scores complete windows offline.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"sort"

	"wantasticmesh/internal/predict"
)

type capture struct {
	Kind             string `json:"kind"`
	Schema           int    `json:"schema"`
	KernelBootID     string `json:"kernel_boot_id"`
	Sequence         uint64 `json:"sequence"`
	CapturedUptimeMs uint64 `json:"captured_uptime_ms"`
	NodeID           string `json:"node_id"`
	AgentBoot        string `json:"agent_boot"`
	LinkCount        int    `json:"link_count"`
	Status           struct {
		Role   string `json:"role"`
		NodeID string `json:"node_id"`
		Boot   string `json:"boot"`
		Links  []struct {
			PeerMAC string `json:"peer_mac"`
			Radio   uint8  `json:"radio"`
		} `json:"links"`
		Telemetry []telemetry `json:"link_telemetry"`
		Surveys   []survey    `json:"surveys"`
		Radios    []radio     `json:"radios"`
	} `json:"status"`
}

type telemetry struct {
	PeerMAC       string   `json:"peer_mac"`
	Radio         uint8    `json:"radio"`
	Signal        int8     `json:"signal_dbm"`
	TXMbps        *float64 `json:"tx_mbps"`
	RXMbps        *float64 `json:"rx_mbps"`
	HasTXRate     *bool    `json:"tx_rate_available"`
	HasRXRate     *bool    `json:"rx_rate_available"`
	HasTXPackets  *bool    `json:"tx_packets_available"`
	HasTXRetries  *bool    `json:"tx_retries_available"`
	HasTXFailed   *bool    `json:"tx_failed_available"`
	HasTXBytes    *bool    `json:"tx_bytes_available"`
	HasRXBytes    *bool    `json:"rx_bytes_available"`
	TXBytes       uint64   `json:"tx_bytes"`
	RXBytes       uint64   `json:"rx_bytes"`
	TXBytesBits   uint8    `json:"tx_bytes_bits"`
	RXBytesBits   uint8    `json:"rx_bytes_bits"`
	TXDurationUs  *uint64  `json:"tx_duration_us"`
	RXDurationUs  *uint64  `json:"rx_duration_us"`
	HasTXDuration bool     `json:"tx_duration_available"`
	HasRXDuration bool     `json:"rx_duration_available"`
	TXPackets     uint32   `json:"tx_packets"`
	TXRetries     uint32   `json:"tx_retries"`
	TXFailed      uint32   `json:"tx_failed"`
	InactiveMs    uint32   `json:"inactive_ms"`
}
type survey struct {
	FreqMHz  int    `json:"freq_mhz"`
	NoiseDBm int8   `json:"noise_dbm"`
	ActiveMs uint64 `json:"active_ms"`
	BusyMs   uint64 `json:"busy_ms"`
}
type radio struct {
	Index    uint8 `json:"index"`
	BandCode int   `json:"band_code"`
	Channel  int   `json:"channel"`
}

type featureRow struct {
	Class      *uint8             `json:"class,omitempty"`
	Sequence   uint64             `json:"sequence"`
	UptimeMs   uint64             `json:"uptime_ms"`
	Link       string             `json:"link"`
	Generation uint64             `json:"generation"`
	SchemaHash string             `json:"schema_hash"`
	Features   predict.FeaturesV2 `json:"features_q8_8"`
}
type report struct {
	ModelSHA256             string             `json:"model_weights_sha256,omitempty"`
	ScoredRows              int                `json:"scored_rows,omitempty"`
	SourceSHA256            string             `json:"source_sha256"`
	SchemaHash              string             `json:"schema_hash"`
	HeaderBoot              string             `json:"header_boot"`
	AgentBoot               string             `json:"agent_boot"`
	StatusRows              int                `json:"status_rows"`
	FeatureRows             int                `json:"feature_rows"`
	Links                   []string           `json:"links"`
	MissingTXDuration       int                `json:"missing_tx_duration"`
	MissingRXDuration       int                `json:"missing_rx_duration"`
	MissingSurvey           int                `json:"missing_survey"`
	InferredTXRatePresence  int                `json:"inferred_tx_rate_presence"`
	InferredRXRatePresence  int                `json:"inferred_rx_rate_presence"`
	UnknownTXRatePresence   int                `json:"unknown_tx_rate_presence"`
	UnknownRXRatePresence   int                `json:"unknown_rx_rate_presence"`
	InferredCounterPresence [5]int             `json:"inferred_counter_presence"`
	UnknownCounterPresence  [5]int             `json:"unknown_counter_presence"`
	CounterResets           int                `json:"counter_resets"`
	WindowGaps              int                `json:"window_gaps"`
	MinRate100Kbps          [2]uint32          `json:"min_rate_100kbps"`
	MaxRate100Kbps          [2]uint32          `json:"max_rate_100kbps"`
	MinFeature              predict.FeaturesV2 `json:"min_features_q8_8"`
	MaxFeature              predict.FeaturesV2 `json:"max_features_q8_8"`
}
type linkState struct {
	ring       []predict.ObservationV2
	uptime     uint64
	generation uint64
}

func rate100Kbps(v *float64) (uint32, error) {
	if v == nil {
		return 0, nil
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > float64(math.MaxUint32)/10 {
		return 0, fmt.Errorf("invalid Mbps %v", *v)
	}
	x := *v * 10
	if math.Abs(x-math.Round(x)) > 0.001 {
		return 0, fmt.Errorf("Mbps lacks 100kbps precision: %v", *v)
	}
	return uint32(math.Round(x)), nil
}
func available(flag *bool, rate uint32) (present, inferred, unknown bool) {
	return available64(flag, uint64(rate))
}
func available64(flag *bool, value uint64) (present, inferred, unknown bool) {
	if flag != nil {
		return *flag, false, false
	}
	if value > 0 {
		return true, true, false
	}
	return false, false, true
}
func reset(a, b predict.ObservationV2) bool {
	if a.TXBytesBits != b.TXBytesBits || a.RXBytesBits != b.RXBytesBits {
		return true
	}
	for _, p := range []struct {
		old, new uint32
		both     bool
	}{{a.TXPackets, b.TXPackets, a.HasTXPackets && b.HasTXPackets}, {a.TXRetries, b.TXRetries, a.HasTXRetries && b.HasTXRetries}, {a.TXFailed, b.TXFailed, a.HasTXFailed && b.HasTXFailed}} {
		if p.both && p.new < p.old && p.old-p.new <= 1<<31 {
			return true
		}
	}
	if (a.HasTXBytes && b.HasTXBytes && b.TXBytes < a.TXBytes && !byteWrap(a.TXBytes, b.TXBytes, a.TXBytesBits)) || (a.HasRXBytes && b.HasRXBytes && b.RXBytes < a.RXBytes && !byteWrap(a.RXBytes, b.RXBytes, a.RXBytesBits)) {
		return true
	}
	if a.HasTXDuration && b.HasTXDuration && b.TXDurationUs < a.TXDurationUs {
		return true
	}
	if a.HasRXDuration && b.HasRXDuration && b.RXDurationUs < a.RXDurationUs {
		return true
	}
	return false
}
func byteWrap(prev, cur uint64, width uint8) bool {
	return width == 32 && prev <= math.MaxUint32 && cur <= math.MaxUint32 && prev-cur > 1<<31
}
func surveyFor(t telemetry, c capture) *survey {
	var band, channel int
	for _, r := range c.Status.Radios {
		if r.Index == t.Radio {
			band, channel = r.BandCode, r.Channel
			break
		}
	}
	if channel == 0 {
		return nil
	}
	var freq int
	switch band {
	case 1:
		freq = 2407 + channel*5
	case 2:
		freq = 5000 + channel*5
	case 3:
		freq = 5950 + channel*5
	}
	for i := range c.Status.Surveys {
		s := &c.Status.Surveys[i]
		if s.FreqMHz == freq && s.NoiseDBm != 0 && s.ActiveMs > 0 {
			return s
		}
	}
	return nil
}

func replay(in io.Reader, features io.Writer, model *predict.MLPV2) (report, error) {
	var out report
	if model != nil {
		out.ModelSHA256 = hex.EncodeToString(model.WeightsSHA256[:])
	}
	h := sha256.New()
	s := bufio.NewScanner(io.TeeReader(in, h))
	s.Buffer(make([]byte, 64*1024), 2*1024*1024)
	w := bufio.NewWriter(features)
	states := map[string]*linkState{}
	var previousUptime, sequence uint64
	line := 0
	for s.Scan() {
		line++
		var c capture
		if err := json.Unmarshal(s.Bytes(), &c); err != nil {
			return out, fmt.Errorf("line %d: %w", line, err)
		}
		if line == 1 {
			if c.Kind != "header" || c.Schema != 1 || c.KernelBootID == "" {
				return out, errors.New("invalid capture header")
			}
			out.HeaderBoot = c.KernelBootID
			continue
		}
		if c.Kind != "status" || c.Sequence != sequence+1 || c.CapturedUptimeMs <= previousUptime || c.NodeID == "" || c.AgentBoot == "" || c.Status.NodeID != c.NodeID || c.Status.Boot != c.AgentBoot || c.Status.Role != "agent" || c.LinkCount != len(c.Status.Links) {
			return out, fmt.Errorf("line %d: capture identity, sequence, or uptime invalid", line)
		}
		if out.AgentBoot != "" && c.AgentBoot != out.AgentBoot {
			return out, fmt.Errorf("line %d: agent boot changed", line)
		}
		out.AgentBoot = c.AgentBoot
		sequence, previousUptime = c.Sequence, c.CapturedUptimeMs
		out.StatusRows++
		if len(c.Status.Telemetry) != c.LinkCount {
			return out, fmt.Errorf("line %d: telemetry count differs from link count", line)
		}
		seen := map[string]bool{}
		for _, t := range c.Status.Telemetry {
			key := fmt.Sprintf("%d/%s", t.Radio, t.PeerMAC)
			if t.PeerMAC == "" || seen[key] {
				return out, fmt.Errorf("line %d: missing or duplicate peer", line)
			}
			seen[key] = true
			matched := false
			for _, l := range c.Status.Links {
				if l.Radio == t.Radio && l.PeerMAC == t.PeerMAC {
					matched = true
					break
				}
			}
			if !matched {
				return out, fmt.Errorf("line %d: telemetry has no matching link", line)
			}
			tx, err := rate100Kbps(t.TXMbps)
			if err != nil {
				return out, fmt.Errorf("line %d: tx: %w", line, err)
			}
			rx, err := rate100Kbps(t.RXMbps)
			if err != nil {
				return out, fmt.Errorf("line %d: rx: %w", line, err)
			}
			htx, itx, utx := available(t.HasTXRate, tx)
			hrx, irx, urx := available(t.HasRXRate, rx)
			counterValues := [5]uint64{uint64(t.TXPackets), uint64(t.TXRetries), uint64(t.TXFailed), t.TXBytes, t.RXBytes}
			counterFlags := [5]*bool{t.HasTXPackets, t.HasTXRetries, t.HasTXFailed, t.HasTXBytes, t.HasRXBytes}
			var counterPresent [5]bool
			for i := range counterValues {
				present, inferred, unknown := available64(counterFlags[i], counterValues[i])
				counterPresent[i] = present
				if inferred {
					out.InferredCounterPresence[i]++
				}
				if unknown {
					out.UnknownCounterPresence[i]++
				}
			}
			if itx {
				out.InferredTXRatePresence++
			}
			if irx {
				out.InferredRXRatePresence++
			}
			if utx {
				out.UnknownTXRatePresence++
			}
			if urx {
				out.UnknownRXRatePresence++
			}
			if t.HasTXDuration && t.TXDurationUs == nil || t.HasRXDuration && t.RXDurationUs == nil {
				return out, fmt.Errorf("line %d: duration marked available without counter", line)
			}
			if !t.HasTXDuration {
				out.MissingTXDuration++
			}
			if !t.HasRXDuration {
				out.MissingRXDuration++
			}
			if t.TXBytesBits != 32 && t.TXBytesBits != 64 || t.RXBytesBits != 32 && t.RXBytesBits != 64 {
				return out, fmt.Errorf("line %d: invalid byte counter width", line)
			}
			if t.TXBytesBits == 32 && t.TXBytes > math.MaxUint32 || t.RXBytesBits == 32 && t.RXBytes > math.MaxUint32 {
				return out, fmt.Errorf("line %d: byte counter exceeds width", line)
			}
			st := states[key]
			if st == nil {
				st = &linkState{}
				states[key] = st
			}
			var delta uint64
			if st.uptime > 0 {
				delta = c.CapturedUptimeMs - st.uptime
			}
			if delta > math.MaxUint32 {
				return out, fmt.Errorf("line %d: delta overflows uint32", line)
			}
			obs := predict.ObservationV2{Observation: predict.Observation{DeltaMs: uint32(delta), RSSI: t.Signal, TXPackets: t.TXPackets, TXRetries: t.TXRetries, TXFailed: t.TXFailed, TXBytes: t.TXBytes, RXBytes: t.RXBytes, TXBytesBits: t.TXBytesBits, RXBytesBits: t.RXBytesBits, InactiveMs: t.InactiveMs}, TXRate100Kbps: tx, RXRate100Kbps: rx, HasTXRate: htx, HasRXRate: hrx, HasTXDuration: t.HasTXDuration, HasRXDuration: t.HasRXDuration, HasTXPackets: counterPresent[0], HasTXRetries: counterPresent[1], HasTXFailed: counterPresent[2], HasTXBytes: counterPresent[3], HasRXBytes: counterPresent[4]}
			if t.TXDurationUs != nil {
				obs.TXDurationUs = *t.TXDurationUs
			}
			if t.RXDurationUs != nil {
				obs.RXDurationUs = *t.RXDurationUs
			}
			if sv := surveyFor(t, c); sv != nil {
				obs.HasSurvey = true
				obs.NoiseDBm = sv.NoiseDBm
				obs.BusyPct = uint8(float64(sv.BusyMs) / float64(sv.ActiveMs) * 255)
			} else {
				out.MissingSurvey++
			}
			if len(st.ring) > 0 && reset(st.ring[len(st.ring)-1], obs) {
				st.ring = nil
				st.generation++
				out.CounterResets++
			}
			if delta > 10000 && len(st.ring) > 0 {
				st.ring = nil
				st.generation++
				out.WindowGaps++
			}
			obs.Generation = st.generation
			st.ring = append(st.ring, obs)
			if len(st.ring) > 8 {
				st.ring = st.ring[1:]
			}
			st.uptime = c.CapturedUptimeMs
			f := predict.ExtractV2(st.ring)
			if out.FeatureRows == 0 {
				out.MinFeature = f
				out.MaxFeature = f
				out.MinRate100Kbps = [2]uint32{tx, rx}
			}
			for i, v := range f {
				if v < out.MinFeature[i] {
					out.MinFeature[i] = v
				}
				if v > out.MaxFeature[i] {
					out.MaxFeature[i] = v
				}
			}
			for i, v := range [2]uint32{tx, rx} {
				if v < out.MinRate100Kbps[i] {
					out.MinRate100Kbps[i] = v
				}
				if v > out.MaxRate100Kbps[i] {
					out.MaxRate100Kbps[i] = v
				}
			}
			schemaHash := predict.V2SchemaHash()
			row := featureRow{Sequence: c.Sequence, UptimeMs: c.CapturedUptimeMs, Link: key, Generation: st.generation, SchemaHash: hex.EncodeToString(schemaHash[:]), Features: f}
			if model != nil && predict.V2WindowReady(st.ring) {
				class := predict.Argmax(model.Forward(f))
				row.Class = &class
				out.ScoredRows++
			}
			b, _ := json.Marshal(row)
			if _, err := w.Write(append(b, '\n')); err != nil {
				return out, err
			}
			out.FeatureRows++
		}
	}
	if err := s.Err(); err != nil {
		return out, err
	}
	if line < 2 {
		return out, errors.New("capture has no statuses")
	}
	if err := w.Flush(); err != nil {
		return out, err
	}
	out.SourceSHA256 = hex.EncodeToString(h.Sum(nil))
	hash := predict.V2SchemaHash()
	out.SchemaHash = hex.EncodeToString(hash[:])
	for k := range states {
		out.Links = append(out.Links, k)
	}
	sort.Strings(out.Links)
	return out, nil
}

func main() {
	input := flag.String("input", "", "field capture JSONL path")
	output := flag.String("output", "", "feature JSONL output path")
	modelPath := flag.String("model", "", "optional schema-verified V2 bundle for offline scoring")
	flag.Parse()
	if *input == "" || *output == "" {
		fmt.Fprintln(os.Stderr, "usage: predict-v2-replay -input capture.jsonl -output features.jsonl")
		os.Exit(2)
	}
	var model *predict.MLPV2
	if *modelPath != "" {
		bundle, err := predict.LoadModelBundle(*modelPath)
		if err != nil {
			fatal(err)
		}
		model, err = predict.DecodeV2Shadow(bundle)
		if err != nil {
			fatal(err)
		}
	}
	in, err := os.Open(*input)
	if err != nil {
		fatal(err)
	}
	defer in.Close()
	out, err := os.Create(*output)
	if err != nil {
		fatal(err)
	}
	defer out.Close()
	rep, err := replay(in, out, model)
	if err != nil {
		out.Close()
		os.Remove(*output)
		fatal(err)
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(b))
}
func fatal(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
