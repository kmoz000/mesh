package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"wantasticmesh/internal/predict"
)

func TestDirectionalSymmetryAndMissingInterval(t *testing.T) {
	replay := func(tx, rx float64) []prediction {
		t.Helper()
		var input, output bytes.Buffer
		write := json.NewEncoder(&input)
		r := row{Boot: "boot", Iface: "ap", Index: 3, Native: &predict.NativeDemandAdvice{}}
		r.RF.Peer = "02:00:00:00:00:01"
		r.Context.AP = true
		r.Context.Freq = 5745
		r.Context.Width = 80
		for step := 1; step <= 5; step++ {
			r.Step = step
			r.RF.Sequence = step
			r.Uptime = float64(step * 2000)
			r.Traffic = &predict.StationTrafficInterval{IntervalNS: 2000000000, TX: &predict.CounterTraffic{BitsPerSecond: tx}, RX: &predict.CounterTraffic{BitsPerSecond: rx}}
			if step == 3 {
				r.Traffic = nil
			}
			if err := write.Encode(r); err != nil {
				t.Fatal(err)
			}
		}
		if err := run(&input, &output); err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(&output)
		var rows []prediction
		for dec.More() {
			var p prediction
			if err := dec.Decode(&p); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, p)
		}
		return rows
	}
	a, b := replay(600e6, 3e6), replay(3e6, 600e6)
	for i, p := range a {
		ready := i == 1 || i == 4
		if (p.Score != nil) != ready || (b[i].Score != nil) != ready {
			t.Fatalf("unexpected coverage at %d", i)
		}
		if ready && *p.Score != *b[i].Score {
			t.Fatalf("direction changed the score at %d", i)
		}
	}
}
