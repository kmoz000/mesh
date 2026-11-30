//go:build linux

package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/predict"
)

// The JSON is byte-identical to the model frozen before the physical holdout.
//
//go:embed service_models/demand_v1.json
var demandWeights []byte

//go:embed service_models/demand_v1.scope.json
var demandManifest []byte

type demandAdvice struct {
	Version   int     `json:"version"`
	Model     string  `json:"model_sha256"`
	Profile   string  `json:"profile"`
	Score     float64 `json:"decision_score"`
	Threshold float64 `json:"warning_threshold"`
	Warning   bool    `json:"warning"`
}

type demandForecaster struct {
	Intercept    float64   `json:"intercept"`
	Coefficients []float64 `json:"coefficients"`
	Threshold    float64   `json:"threshold"`

	scope                     *serviceScope
	digest                    string
	previous, older           float64
	count, step, ifindex, phy int
	when                      time.Time
	association               associationStamp
	peer                      [6]byte
	frequency                 uint32
	width                     uint16
}

func loadDemandForecaster() (*demandForecaster, error) {
	var d demandForecaster
	if err := json.Unmarshal(demandWeights, &d); err != nil {
		return nil, err
	}
	if len(d.Coefficients) != 7 {
		return nil, errors.New("invalid demand model coefficient count")
	}
	d.digest = fmt.Sprintf("%x", sha256.Sum256(demandWeights))
	d.scope = decodeServiceScope(demandManifest, d.digest)
	if d.scope.unavailable != "" {
		return nil, errors.New(d.scope.unavailable)
	}
	return &d, nil
}

// A scope change or a missing sample discards both lags. RSSI, service results,
// and workload timing are never substituted for the measured RF demand vector.
func (d *demandForecaster) observe(ch nl80211.Interface, peer [6]byte, step int, now time.Time,
	f predict.FeaturesV2, ready bool, association associationStamp) *demandAdvice {
	var mask uint16
	for i, v := range f[17:] {
		if v != 0 {
			mask |= 1 << i
		}
	}
	// Retry fraction requires packets and retries at both endpoints. The two
	// rates and byte deltas use the other four availability channels.
	if ch.Ifindex <= 0 || ch.Name == "" || ch.Wiphy < 0 || ch.Wiphy > 255 || ch.Type != d.scope.iftype ||
		!ch.HaveFreq || ch.FreqMHz == 0 || ch.WidthMHz == 0 || peer == ([6]byte{}) || peer[0]&1 != 0 ||
		f[17] == 0 || f[18] == 0 || f[22] == 0 || f[23] == 0 || f[25] == 0 || f[26] == 0 {
		d.count = 0
		return nil
	}
	elapsed := now.Sub(d.when)
	if step != d.step+1 || ch.Ifindex != d.ifindex || ch.Wiphy != d.phy || peer != d.peer || ch.FreqMHz != d.frequency || ch.WidthMHz != d.width || elapsed < 1500*time.Millisecond ||
		elapsed > 2500*time.Millisecond || (association.available() || d.association.available()) && !association.continues(d.association, elapsed) {
		d.count = 0
	}
	load := math.Log1p(float64(f[11]) + float64(f[12]))
	var result *demandAdvice
	if ready && d.count >= 2 {
		x := [7]float64{load, d.previous, load - d.previous, d.previous - d.older, float64(f[7]) / 256, float64(f[9]) / 256, float64(f[4]) / 256}
		var sum float64
		for i, v := range x {
			sum += v * d.Coefficients[i]
		}
		score := d.Intercept + sum
		profile := "unvalidated_shadow"
		if d.scope.reason(ch, uint8(ch.Wiphy), ch.Ifindex, ch.Name, peer, mask) == "" {
			profile = "measured_profile"
		}
		result = &demandAdvice{Version: 1, Model: d.digest, Profile: profile, Score: score, Threshold: d.Threshold, Warning: score >= d.Threshold}
	}
	d.older, d.previous = d.previous, load
	if d.count < 2 {
		d.count++
	}
	d.step, d.ifindex, d.phy, d.when, d.association = step, ch.Ifindex, ch.Wiphy, now, association
	d.peer, d.frequency, d.width = peer, ch.FreqMHz, ch.WidthMHz
	return result
}
