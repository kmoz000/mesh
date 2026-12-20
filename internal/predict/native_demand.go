package predict

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

//go:embed native_demand_v2.json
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

// NativeLoadRuleAdvice is the fixed, development-set native payload-rate
// comparator. It is published only after the operator verifies the measured
// AP/peer scheduler profile; it never controls routing or radio settings.
type NativeLoadRuleAdvice struct {
	SourceModelSHA256 string  `json:"source_model_sha256"`
	ObservedMbps      float64 `json:"observed_native_total_mbps"`
	ThresholdMbps     float64 `json:"warning_threshold_mbps"`
	Warning           bool    `json:"warning"`
	Profile           string  `json:"profile"`
}

type NativeDemandForecaster struct {
	model struct {
		Version                 int
		Intercept               float64
		Coefficients            []float64
		Threshold               float64
		NativeLoadThresholdMbps float64 `json:"native_load_threshold_mbps"`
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
	if d.model.Version != 2 || len(d.model.Coefficients) != 4 ||
		math.IsNaN(d.model.NativeLoadThresholdMbps) || math.IsInf(d.model.NativeLoadThresholdMbps, 0) ||
		d.model.NativeLoadThresholdMbps <= 0 {
		return nil, fmt.Errorf("invalid native demand model")
	}
	d.digest = fmt.Sprintf("%x", sha256.Sum256(nativeDemandWeights))
	return d, nil
}

// Validate before changing lag state. This is the same byte-derived rate
// contract used by the field replay, including a genuine idle zero.
func nativeRates(traffic *StationTrafficInterval) (tx, rx float64, ok bool) {
	if traffic == nil || traffic.IntervalNS < int64(1500*time.Millisecond) || traffic.IntervalNS > int64(2500*time.Millisecond) {
		return
	}
	valid := func(c *CounterTraffic) bool {
		if c == nil || (c.CounterBits != 32 && c.CounterBits != 64) || (c.CounterBits == 32 && c.DeltaBytes > math.MaxUint32) {
			return false
		}
		got := c.BitsPerSecond
		want := float64(c.DeltaBytes) * 8 / (float64(traffic.IntervalNS) / 1e9)
		return !math.IsNaN(got) && !math.IsInf(got, 0) && got >= 0 && math.Abs(got-want) <= 1e-12*max(1, math.Abs(got), want)
	}
	if !valid(traffic.TX) || !valid(traffic.RX) {
		return
	}
	return traffic.TX.BitsPerSecond / 1e6, traffic.RX.BitsPerSecond / 1e6, true
}

// NativeLoadRule uses exactly the frozen total-rate threshold. The caller must
// have received an Observe advisory for this same interval and independently
// verified the live local scheduler allocation for the exact AP and peer.
func (d *NativeDemandForecaster) NativeLoadRule(traffic *StationTrafficInterval, profileMatched bool) *NativeLoadRuleAdvice {
	tx, rx, valid := nativeRates(traffic)
	if !profileMatched || !valid {
		return nil
	}
	total := tx + rx
	return &NativeLoadRuleAdvice{SourceModelSHA256: d.digest, ObservedMbps: total,
		ThresholdMbps: d.model.NativeLoadThresholdMbps, Warning: total >= d.model.NativeLoadThresholdMbps,
		Profile: "matched_local_scheduler_profile_shadow"}
}

// Observe consumes only native intervals from MeasureStationTraffic. That meter
// rejects association/counter resets; an absent interval breaks the lag here.
func (d *NativeDemandForecaster) Observe(link NativeDemandLink, step int, warm bool, traffic *StationTrafficInterval) *NativeDemandAdvice {
	tx, rx, valid := nativeRates(traffic)
	if link.Interface == "" || link.Ifindex <= 0 || link.Radio < 0 || link.Peer == ([6]byte{}) || link.Peer[0]&1 != 0 ||
		link.Frequency == 0 || link.Width == 0 || step <= 0 || !valid {
		d.step = 0
		return nil
	}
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
	// The scorer only has counter samples. The Linux sampler can annotate
	// this result after verifying the current peer scheduler allocation.
	return &NativeDemandAdvice{Model: d.digest, Score: score, Threshold: d.model.Threshold, Warning: score >= d.model.Threshold,
		Profile: "unvalidated_shadow", Validation: "T2 AP, 5745 MHz/80 MHz, native 30 Mbit/s scheduler, 2 s cadence"}
}
