// Command predict-v2-shadow-sim exercises the exact V2 extractor and integer
// scorer on labeled synthetic link episodes. It is a wiring check, not field
// model training, calibration, or production qualification.
package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"

	"wantasticmesh/internal/predict"
)

const (
	episodesPerClass = 100
	ticks            = 16
	outageTick       = 14
	seed             = 913
)

type report struct {
	Evidence                   string `json:"evidence"`
	Seed                       int64  `json:"seed"`
	SchemaHash                 string `json:"schema_hash"`
	FixtureWeightsSHA256       string `json:"fixture_weights_sha256"`
	NegativeEpisodes           int    `json:"negative_episodes"`
	SyntheticFadeEpisodes      int    `json:"synthetic_fade_episodes"`
	NegativeFalseAlarmEpisodes int    `json:"negative_false_alarm_episodes"`
	SyntheticFadeEarlyWarnings int    `json:"synthetic_fade_early_warnings"`
	MissingTXDurationSamples   int    `json:"missing_tx_duration_samples"`
	MissingSurveySamples       int    `json:"missing_survey_samples"`
	ScoredSamples              int    `json:"scored_samples"`
	FieldAccuracyQualified     bool   `json:"field_accuracy_qualified"`
	Interpretation             string `json:"interpretation"`
}

func fixture() (*predict.MLPV2, error) {
	// Hand-built threshold circuit: hidden = max(0, -RSSI_Q8 - 110),
	// class 0 bias 30, class 2 activation from hidden. It is NOT trained.
	count := 16*predict.V2InputSize + 16 + 8*16 + 8 + 3*8 + 3
	raw := make([]byte, count*2)
	put := func(index int, value int16) { binary.LittleEndian.PutUint16(raw[index*2:], uint16(value)) }
	put(0, -256)
	put(16*predict.V2InputSize, -110)
	put(16*predict.V2InputSize+16, 256)
	class3 := 16*predict.V2InputSize + 16 + 8*16 + 8
	put(class3+16, 256)
	put(class3+3*8, 30)
	b, err := predict.BundleWeightsV2(raw)
	if err != nil {
		return nil, err
	}
	parsed, err := predict.ParseModelBundle(b)
	if err != nil {
		return nil, err
	}
	return predict.DecodeV2Shadow(parsed)
}

func run() (report, error) {
	m, err := fixture()
	if err != nil {
		return report{}, err
	}
	rng := rand.New(rand.NewSource(seed))
	hash := predict.V2SchemaHash()
	r := report{Evidence: "synthetic wiring replay only", Seed: seed, SchemaHash: fmt.Sprintf("%x", hash), FixtureWeightsSHA256: fmt.Sprintf("%x", m.WeightsSHA256), NegativeEpisodes: episodesPerClass, SyntheticFadeEpisodes: episodesPerClass,
		Interpretation: "Hand-built threshold fixture and synthetic labels; no field recall, calibration, or production action evidence"}
	for incident := 0; incident < 2; incident++ {
		for ep := 0; ep < episodesPerClass; ep++ {
			var ring []predict.ObservationV2
			var consecutive int
			alarm := -1
			slope := 2 + rng.Intn(3)
			for tick := 0; tick < ticks; tick++ {
				rssi := -45 + rng.Intn(5) - 2
				if incident == 1 {
					rssi -= slope * tick
				}
				obs := predict.ObservationV2{Observation: predict.Observation{DeltaMs: 2000, RSSI: int8(rssi), TXPackets: uint32(100 + tick*100), TXRetries: uint32(1 + tick), TXFailed: 0, TXBytes: uint64(1000 + tick*10000), RXBytes: uint64(2000 + tick*10000), TXBytesBits: 32, RXBytesBits: 32}, TXRate100Kbps: 48000, RXRate100Kbps: 64000, HasTXRate: true, HasRXRate: true, HasTXPackets: true, HasTXRetries: true, HasTXFailed: true, HasTXBytes: true, HasRXBytes: true}
				ring = append(ring, obs)
				if len(ring) > 8 {
					ring = ring[1:]
				}
				features := predict.ExtractV2(ring)
				if features[19] != 0 || features[20] != 0 || features[21] != 0 {
					return report{}, fmt.Errorf("missing channel marked present")
				}
				r.MissingTXDurationSamples++
				r.MissingSurveySamples++
				if !predict.V2WindowReady(ring) {
					continue
				}
				r.ScoredSamples++
				if predict.Argmax(m.Forward(features)) == 2 {
					consecutive++
				} else {
					consecutive = 0
				}
				if consecutive >= 2 && alarm < 0 {
					alarm = tick
				}
			}
			if incident == 0 && alarm >= 0 {
				r.NegativeFalseAlarmEpisodes++
			}
			if incident == 1 && alarm >= outageTick-5 && alarm < outageTick {
				r.SyntheticFadeEarlyWarnings++
			}
		}
	}
	return r, nil
}

func main() {
	r, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = json.NewEncoder(os.Stdout).Encode(r)
}
