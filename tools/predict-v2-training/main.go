// Convert simulated radio observations to production V2 features or integer scores.
// Episode and tick identify independent simulations. Labels stay outside the scorer.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"

	"wantasticmesh/internal/predict"
)

type reading struct {
	Episode, Tick, Outage, Imminent                      int
	RSSI, Noise, Busy, Retry, Failure, Goodput, Inactive float64
	TxPHY                                                float64 `json:"tx_phy"`
	RxPHY                                                float64 `json:"rx_phy"`
	Duration                                             bool
}

func run() error {
	bundlePath := flag.String("model", "", "optional V2 bundle for integer scoring")
	pack := flag.String("pack", "", "read Q8.8 payload from this file and write a V2 bundle to stdout")
	flag.Parse()
	if *pack != "" {
		payload, err := os.ReadFile(*pack)
		if err != nil {
			return err
		}
		bundle, err := predict.BundleWeightsV2(payload)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(bundle)
		return err
	}
	var model *predict.MLPV2
	if *bundlePath != "" {
		bundle, err := predict.LoadModelBundle(*bundlePath)
		if err != nil {
			return err
		}
		model, err = predict.DecodeV2Shadow(bundle)
		if err != nil {
			return err
		}
	}
	dec := json.NewDecoder(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	var obs predict.ObservationV2
	var ring []predict.ObservationV2
	prevEp, prevTick := -1, -1
	for {
		var s reading
		err := dec.Decode(&s)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if s.Episode != prevEp {
			if s.Episode != prevEp+1 || s.Tick != 0 {
				return fmt.Errorf("episode discontinuity")
			}
			obs = predict.ObservationV2{}
			ring = nil
			prevTick = -1
		}
		if s.Tick != prevTick+1 {
			return fmt.Errorf("tick discontinuity")
		}
		prevEp, prevTick = s.Episode, s.Tick
		obs.DeltaMs = 2000
		obs.RSSI = int8(math.Round(s.RSSI))
		obs.NoiseDBm = int8(math.Round(s.Noise))
		obs.BusyPct = uint8(math.Round(255 * s.Busy))
		obs.InactiveMs = uint32(s.Inactive * 1000)
		obs.TXRate100Kbps = uint32(math.Round(s.TxPHY * 10000))
		obs.RXRate100Kbps = uint32(math.Round(s.RxPHY * 10000))
		// Assume symmetric payload load over two seconds and 1,200 bytes per packet.
		bytes := uint64(s.Goodput * 2e9 / 8)
		packets := uint32(bytes / 1200)
		obs.TXBytes += bytes
		obs.RXBytes += bytes
		obs.TXBytesBits = 64
		obs.RXBytesBits = 64
		obs.TXPackets += packets
		obs.TXFailed += uint32(float64(packets) * s.Failure)
		obs.TXRetries += uint32(float64(packets) * s.Retry)
		obs.TXDurationUs += uint64(2e6 * min(1, s.Goodput/s.TxPHY))
		obs.RXDurationUs += uint64(2e6 * min(1, s.Goodput/s.RxPHY))
		// Independently vary firmware counter visibility across episodes.
		obs.HasTXRate = true
		obs.HasRXRate = s.Episode%13 != 0
		obs.HasTXDuration = s.Duration
		obs.HasRXDuration = s.Duration
		obs.HasSurvey = s.Episode%3 != 0
		obs.HasTXPackets = true
		obs.HasTXRetries = true
		obs.HasTXFailed = s.Episode%2 != 0
		obs.HasTXBytes = true
		obs.HasRXBytes = true
		ring = append(ring, obs)
		if len(ring) > 8 {
			ring = ring[1:]
		}
		if !predict.V2WindowReady(ring) {
			continue
		}
		features := predict.ExtractV2(ring)
		// Imminent means the next five two-second samples contain an outage.
		label := 0
		if s.Imminent == 1 {
			label = 2
		} else if s.Failure >= 0.10 {
			label = 1
		}
		fmt.Fprintf(out, "%d,%d,%d,%d", s.Episode, s.Tick, s.Outage, label)
		if model != nil {
			fmt.Fprintf(out, ",%d", predict.Argmax(model.Forward(features)))
		} else {
			for _, v := range features {
				fmt.Fprintf(out, ",%d", v)
			}
		}
		fmt.Fprintln(out)
	}
	return out.Flush()
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
