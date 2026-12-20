package predict

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"math"
	"net"
	"os"
	"strconv"
	"testing"
)

func TestNativeDemandPhysicalHoldout(t *testing.T) {
	f, err := os.Open("../../docs/validation/evidence/t2-native-demand-5g/holdout/rf.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	g, err := os.Open("testdata/native_demand_holdout.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	records, err := csv.NewReader(g).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	model, err := NewNativeDemandForecaster()
	if err != nil {
		t.Fatal(err)
	}
	if model.digest != "ec22bde8cb9c3c2e1a6feb057190df7c224e6139cafca92611a89cb418ed3a65" {
		t.Fatal("v2 native-demand model digest changed")
	}
	scan := bufio.NewScanner(z)
	rows, scored := 0, 0
	for scan.Scan() {
		var r struct {
			Name    string `json:"interface"`
			Ifindex int
			Traffic *StationTrafficInterval `json:"station_traffic"`
			RF      struct {
				Peer  string
				Radio int
				Seq   int  `json:"trace_sequence"`
				Warm  bool `json:"score_available"`
			}
		}
		if err = json.Unmarshal(scan.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		mac, err := net.ParseMAC(r.RF.Peer)
		if err != nil {
			t.Fatal(err)
		}
		link := NativeDemandLink{Interface: r.Name, Ifindex: r.Ifindex, Radio: r.RF.Radio, Peer: [6]byte(mac), Frequency: 5745, Width: 80}
		a := model.Observe(link, r.RF.Seq, r.RF.Warm, r.Traffic)
		rows++
		if !r.RF.Warm {
			if a != nil {
				t.Fatal("premature forecast")
			}
			continue
		}
		if a == nil || a.Profile != "unvalidated_shadow" {
			t.Fatal("missing forecast or unverified scope")
		}
		scored++
		if scored >= len(records) {
			t.Fatal("extra score")
		}
		ref := records[scored]
		want, err := strconv.ParseFloat(ref[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		// The reference CSV remains the historical v1 replay. Its score
		// parity must hold while v2 applies a development-only operating point.
		if ref[0] != strconv.Itoa(r.RF.Seq) || math.Abs(want-a.Score) > 1e-12 ||
			(ref[2] == "1") != (want >= 0.19220060902513203) || a.Warning != (want >= 1.0) {
			t.Fatalf("row %d: got %+v, reference %v", r.RF.Seq, a, ref)
		}
	}
	if err = scan.Err(); err != nil {
		t.Fatal(err)
	}
	if scored != 69 || rows != 76 || len(records) != scored+1 {
		t.Fatalf("%d rows/%d scores", rows, scored)
	}
}

// Frozen Python native_load baseline decisions from two independently acquired
// physical T2 sessions. These sequences are deliberately not inferred from the
// Go rule under test.
func TestNativeLoadRulePhysicalParity(t *testing.T) {
	cases := []struct {
		name string
		want []int
	}{
		{"t2-native-demand-5g/holdout", []int{13, 14, 15, 16, 27, 28, 29, 30, 31, 40, 41, 42, 43, 44, 54, 55, 56, 57, 58, 59, 60, 61}},
		{"t2-native-demand-rc-cohort-2026-11-30", []int{20, 21, 22, 23, 24, 25, 26, 27, 28, 36, 37, 38, 39, 40, 41, 50, 51, 52, 53, 54, 55, 56, 57}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.Open("../../docs/validation/evidence/" + tc.name + "/rf.jsonl.gz")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			z, err := gzip.NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			model, err := NewNativeDemandForecaster()
			if err != nil {
				t.Fatal(err)
			}
			want := make(map[int]bool, len(tc.want))
			for _, seq := range tc.want {
				want[seq] = true
			}
			scan := bufio.NewScanner(z)
			ready, warned := 0, 0
			for scan.Scan() {
				var row struct {
					Name    string `json:"interface"`
					Ifindex int
					Traffic *StationTrafficInterval `json:"station_traffic"`
					RF      struct {
						Peer  string
						Radio int
						Seq   int  `json:"trace_sequence"`
						Warm  bool `json:"score_available"`
					}
				}
				if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
					t.Fatal(err)
				}
				mac, err := net.ParseMAC(row.RF.Peer)
				if err != nil {
					t.Fatal(err)
				}
				link := NativeDemandLink{Interface: row.Name, Ifindex: row.Ifindex, Radio: row.RF.Radio,
					Peer: [6]byte(mac), Frequency: 5745, Width: 80}
				advice := model.Observe(link, row.RF.Seq, row.RF.Warm, row.Traffic)
				if advice == nil {
					continue
				}
				if model.NativeLoadRule(row.Traffic, false) != nil {
					t.Fatal("unmatched profile received native rule")
				}
				rule := model.NativeLoadRule(row.Traffic, true)
				if rule == nil || rule.ThresholdMbps != 9.122433116827096 ||
					rule.SourceModelSHA256 != model.digest || rule.Warning != want[row.RF.Seq] {
					t.Fatalf("sequence %d: rule %+v", row.RF.Seq, rule)
				}
				ready++
				if rule.Warning {
					warned++
				}
			}
			if err := scan.Err(); err != nil {
				t.Fatal(err)
			}
			if ready != 69 || warned != len(tc.want) {
				t.Fatalf("ready=%d warned=%d expected=%d", ready, warned, len(tc.want))
			}
		})
	}
}

func TestNativeDemandContinuity(t *testing.T) {
	d, err := NewNativeDemandForecaster()
	if err != nil {
		t.Fatal(err)
	}
	l := NativeDemandLink{Interface: "private-ap", Ifindex: 7, Radio: 2, Peer: [6]byte{2, 1, 2, 3, 4, 5}, Frequency: 5240, Width: 40}
	iv := StationTrafficInterval{IntervalNS: 2e9, TX: &CounterTraffic{CounterBits: 32}, RX: &CounterTraffic{CounterBits: 32}}
	if d.Observe(l, 1, true, &iv) != nil || d.Observe(l, 2, true, &iv) == nil {
		t.Fatal("measured zero rate must be usable after one lag")
	}
	l.Peer[5]++
	if d.Observe(l, 3, true, &iv) != nil || d.Observe(l, 4, true, &iv) == nil {
		t.Fatal("peer transition")
	}
	l.Ifindex++
	if d.Observe(l, 5, true, &iv) != nil || d.Observe(l, 7, true, &iv) != nil {
		t.Fatal("generation or sample gap")
	}
	if d.Observe(l, 8, true, nil) != nil || d.Observe(l, 9, true, &iv) != nil {
		t.Fatal("dropped telemetry")
	}
	iv.RX = nil
	if d.Observe(l, 10, true, &iv) != nil {
		t.Fatal("missing counter")
	}
	iv.RX = &CounterTraffic{CounterBits: 32}
	if d.Observe(l, 11, true, &iv) != nil {
		t.Fatal("history survived missing counter")
	}
	iv.IntervalNS = 3e9
	if d.Observe(l, 12, true, &iv) != nil {
		t.Fatal("stale interval")
	}
}

func TestNativeInvalidRatesBreakLag(t *testing.T) {
	model, e := NewNativeDemandForecaster()
	if e != nil {
		t.Fatal(e)
	}
	l := NativeDemandLink{Interface: "ap", Ifindex: 7, Radio: 0, Peer: [6]byte{2, 0, 0, 0, 0, 1}, Frequency: 5745, Width: 80}
	iv := StationTrafficInterval{IntervalNS: 2e9, TX: &CounterTraffic{CounterBits: 32}, RX: &CounterTraffic{CounterBits: 64}}
	for _, v := range []float64{-1, math.NaN(), math.Inf(1), 1} {
		model.Observe(l, 1, true, &iv)
		iv.TX.BitsPerSecond = v
		if model.Observe(l, 2, true, &iv) != nil || model.NativeLoadRule(&iv, true) != nil {
			t.Fatalf("accepted %v", v)
		}
		iv.TX.BitsPerSecond = 0
		if model.Observe(l, 3, true, &iv) != nil || model.Observe(l, 4, true, &iv) == nil {
			t.Fatal("invalid sample contaminated lag or recovery")
		}
	}
	for _, change := range []func(){func() { l.Width = 40 }, func() { l.Frequency = 5580 }} {
		model.Observe(l, 5, true, &iv)
		change()
		if model.Observe(l, 6, true, &iv) != nil || model.Observe(l, 7, true, &iv) == nil {
			t.Fatal("RF transition retained lag or failed to recover")
		}
	}
}
