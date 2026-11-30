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
	if model.digest != "6223446d16e0c5e318e88d7e91befb0e61d2c9cad4b848cf1fc095195b3f6c6e" {
		t.Fatal("frozen weight digest changed")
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
		if ref[0] != strconv.Itoa(r.RF.Seq) || math.Abs(want-a.Score) > 1e-12 || a.Warning != (ref[2] == "1") {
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

func TestNativeDemandContinuity(t *testing.T) {
	d, err := NewNativeDemandForecaster()
	if err != nil {
		t.Fatal(err)
	}
	l := NativeDemandLink{Interface: "private-ap", Ifindex: 7, Radio: 2, Peer: [6]byte{2, 1, 2, 3, 4, 5}, Frequency: 5240, Width: 40}
	iv := StationTrafficInterval{IntervalNS: 2e9, TX: &CounterTraffic{}, RX: &CounterTraffic{}}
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
	iv.RX = &CounterTraffic{}
	if d.Observe(l, 11, true, &iv) != nil {
		t.Fatal("history survived missing counter")
	}
	iv.IntervalNS = 3e9
	if d.Observe(l, 12, true, &iv) != nil {
		t.Fatal("stale interval")
	}
}
