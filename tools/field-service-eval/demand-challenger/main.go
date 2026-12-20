// Stream a research forecast alongside cameshd native-demand observations.
package main

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"

	"wantasticmesh/internal/predict"
)

//go:embed weights.json
var weights []byte

type identity struct {
	Boot         string
	Interface    string
	Index, Radio int
	Peer         string
	Freq, Width  int
}
type row struct {
	Boot   string  `json:"kernel_boot_id"`
	Iface  string  `json:"interface"`
	Index  int     `json:"ifindex"`
	Step   int     `json:"sample_index"`
	Uptime float64 `json:"uptime_ms"`
	RF     struct {
		Sequence int `json:"trace_sequence"`
		Radio    int
		Peer     string
	} `json:"rf"`
	Context struct {
		AP    bool
		Freq  int `json:"frequency_mhz"`
		Width int `json:"width_mhz"`
	} `json:"native_context"`
	Traffic *predict.StationTrafficInterval `json:"station_traffic"`
	Native  *predict.NativeDemandAdvice     `json:"native_service_congestion_advisory"`
}
type prediction struct {
	Sequence int      `json:"sequence"`
	Uptime   float64  `json:"uptime_ms"`
	Digest   string   `json:"model_sha256"`
	Score    *float64 `json:"score,omitempty"`
	Warning  *bool    `json:"warning,omitempty"`
}

func run(in io.Reader, out io.Writer) error {
	var m struct {
		Coefficients         []float64
		Intercept, Threshold float64
	}
	if err := json.Unmarshal(weights, &m); err != nil {
		return err
	}
	if len(m.Coefficients) != 4 {
		return fmt.Errorf("expected four coefficients")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(weights))
	var previous identity
	var step int
	var uptime, prior float64
	scan := bufio.NewScanner(in)
	enc := json.NewEncoder(out)
	for scan.Scan() {
		var r row
		if err := json.Unmarshal(scan.Bytes(), &r); err != nil {
			return err
		}
		id := identity{r.Boot, r.Iface, r.Index, r.RF.Radio, r.RF.Peer, r.Context.Freq, r.Context.Width}
		p := prediction{Sequence: r.RF.Sequence, Uptime: r.Uptime, Digest: digest}
		t := r.Traffic
		if r.Context.AP && t != nil && t.TX != nil && t.RX != nil && t.IntervalNS >= 1500000000 && t.IntervalNS <= 2500000000 {
			tx, rx := t.TX.BitsPerSecond/1e6, t.RX.BitsPerSecond/1e6
			total := math.Log1p(tx + rx)
			if r.Native != nil && step > 0 && r.Step == step+1 && id == previous && r.Uptime-uptime >= 1500 && r.Uptime-uptime <= 2500 {
				x := [4]float64{math.Log1p(max(tx, rx)), math.Log1p(min(tx, rx)), prior, max(0, total-prior)}
				score := m.Intercept
				for i, v := range x {
					score += v * m.Coefficients[i]
				}
				warning := score >= m.Threshold
				p.Score, p.Warning = &score, &warning
			}
			previous, step, uptime, prior = id, r.Step, r.Uptime, total
		} else {
			step = 0
		}
		if err := enc.Encode(p); err != nil {
			return err
		}
	}
	return scan.Err()
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
