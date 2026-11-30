package predict

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

//go:embed native_demand_v1.json
var nativeDemandWeights []byte

// NativeDemandLink identifies one AP-to-station observation stream.
type NativeDemandLink struct {
	Interface string
	Ifindex   int
	Radio     int
	Peer      [6]byte
	Frequency uint32
	Width     uint16
}

type NativeDemandAdvice struct {
	SchedulerLimitMbps uint32  `json:"local_scheduler_limit_mbps,omitempty"`
	Model              string  `json:"model_sha256"`
	Score              float64 `json:"decision_score"`
	Threshold          float64 `json:"warning_threshold"`
	Warning            bool    `json:"warning"`
	Profile            string  `json:"profile"`
	Validation         string  `json:"validation_profile"`
}

type NativeDemandForecaster struct {
	model struct {
		Version      int
		Intercept    float64
		Coefficients []float64
		Threshold    float64
	}
	digest     string
	link       NativeDemandLink
	step       int
	priorTotal float64
}

func NewNativeDemandForecaster() (*NativeDemandForecaster, error) {
	d := &NativeDemandForecaster{}
	if err := json.Unmarshal(nativeDemandWeights, &d.model); err != nil {
		return nil, err
	}
	if d.model.Version != 1 || len(d.model.Coefficients) != 4 {
		return nil, fmt.Errorf("invalid native demand model")
	}
	d.digest = fmt.Sprintf("%x", sha256.Sum256(nativeDemandWeights))
	return d, nil
}

// Observe consumes only native intervals from MeasureStationTraffic. That meter
// rejects association/counter resets; an absent interval breaks the lag here.
func (d *NativeDemandForecaster) Observe(link NativeDemandLink, step int, warm bool, traffic *StationTrafficInterval) *NativeDemandAdvice {
	if link.Interface == "" || link.Ifindex <= 0 || link.Radio < 0 || link.Peer == ([6]byte{}) || link.Peer[0]&1 != 0 ||
		link.Frequency == 0 || link.Width == 0 || step <= 0 || traffic == nil || traffic.TX == nil || traffic.RX == nil ||
		traffic.IntervalNS < int64(1500*time.Millisecond) || traffic.IntervalNS > int64(2500*time.Millisecond) {
		d.step = 0
		return nil
	}
	tx, rx := traffic.TX.BitsPerSecond/1e6, traffic.RX.BitsPerSecond/1e6
	total := math.Log1p(tx + rx)
	haveLag := d.step != 0 && step == d.step+1 && link == d.link
	previous := d.priorTotal
	d.priorTotal, d.link, d.step = total, link, step
	if !warm || !haveLag {
		return nil
	}
	features := [4]float64{math.Log1p(tx), math.Log1p(rx), previous, total - previous}
	sum := 0.0
	for i, value := range features {
		sum += value * d.model.Coefficients[i]
	}
	score := d.model.Intercept + sum
	// The sampler does not read the effective native TDMA peer limit. A
	// matching frequency and width alone cannot establish the tested profile.
	return &NativeDemandAdvice{Model: d.digest, Score: score, Threshold: d.model.Threshold, Warning: score >= d.model.Threshold,
		Profile: "unvalidated_shadow", Validation: "T2 AP, 5745 MHz/80 MHz, native 30 Mbit/s scheduler, 2 s cadence"}
}
