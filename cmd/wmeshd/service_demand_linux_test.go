//go:build linux

package main

import (
	"bufio"
	"compress/gzip"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/predict"
)

//go:embed testdata/demand_v1_holdout.csv
var demandGolden string

func TestServiceDemandFieldParity(t *testing.T) {
	path := os.Getenv("CAMESH_DEMAND_RF")
	if path == "" {
		path = "../../docs/validation/evidence/t2-congestion-third-2026-11-30/rf.jsonl.gz"
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	scores, err := csv.NewReader(strings.NewReader(demandGolden)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	reference := map[int]float64{}
	warnings := map[int]bool{}
	for _, record := range scores[1:] {
		seq, err := strconv.Atoi(record[0])
		if err != nil {
			t.Fatal(err)
		}
		score, err := strconv.ParseFloat(record[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		reference[seq], warnings[seq] = score, record[2] == "1"
	}
	d, err := loadDemandForecaster()
	if err != nil {
		t.Fatal(err)
	}
	if d.digest != "3ded9079753455c7e222da1633049d53e1d1fd64964f2a4377adf9127251ad5c" {
		t.Fatal("unexpected frozen model digest")
	}
	rows, scored, alarmed := 0, 0, 0
	var maxError float64
	scan := bufio.NewScanner(z)
	for scan.Scan() {
		var row struct {
			Name   string `json:"interface"`
			Index  int    `json:"ifindex"`
			Uptime int64  `json:"uptime_ms"`
			RF     struct {
				Sequence  int                `json:"trace_sequence"`
				Radio     int                `json:"radio"`
				Peer      string             `json:"peer"`
				Features  predict.FeaturesV2 `json:"features_q8_8"`
				Available bool               `json:"score_available"`
			} `json:"rf"`
		}
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		mac, err := net.ParseMAC(row.RF.Peer)
		if err != nil {
			t.Fatal(err)
		}
		// Role and channel were independently captured at both trial boundaries.
		ch := nl80211.Interface{Name: row.Name, Ifindex: row.Index, Wiphy: row.RF.Radio, Type: nl80211.InterfaceTypeAP, HaveFreq: true, FreqMHz: 6595, WidthMHz: 160}
		seq := row.RF.Sequence
		got := d.observe(ch, [6]byte(mac), seq, time.UnixMilli(row.Uptime), row.RF.Features, row.RF.Available, associationStamp{}, nil)
		rows++
		want, ok := reference[seq]
		if (got != nil) != ok {
			t.Fatalf("sequence %d availability differs from Python", seq)
		}
		if !ok {
			continue
		}
		if got.Profile != "measured_profile" {
			t.Fatal("incorrect field profile classification")
		}
		diff := math.Abs(got.Score - want)
		if math.IsNaN(diff) || diff > 1e-12 || got.Warning != warnings[seq] {
			t.Fatalf("sequence %d Go %+v Python %.17g %v", seq, got, want, warnings[seq])
		}
		maxError = math.Max(maxError, diff)
		scored++
		if got.Warning {
			alarmed++
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if rows != 111 || scored != 104 || len(reference) != scored {
		t.Fatalf("row counts %d/%d/%d", rows, scored, len(reference))
	}
	t.Logf("rows=%d scored=%d warmup=%d warning=%d max_absolute_logit_error=%.17g", rows, scored, rows-scored, alarmed, maxError)
}

func demandTestInput(d *demandForecaster) (nl80211.Interface, predict.FeaturesV2) {
	ch := nl80211.Interface{Name: d.scope.profile.InterfaceName, Ifindex: 61, Wiphy: 3, Type: nl80211.InterfaceTypeAP, HaveFreq: true, FreqMHz: 6595, WidthMHz: 160}
	var f predict.FeaturesV2
	for i := 0; i < 10; i++ {
		if *d.scope.profile.Presence&(1<<i) != 0 {
			f[17+i] = 256
		}
	}
	f[11], f[12] = 2, 17
	return ch, f
}

func TestServiceDemandResets(t *testing.T) {
	for _, scenario := range []string{"scope", "absent_counter", "rejoin", "ifindex", "sequence", "cadence", "warmup"} {
		t.Run(scenario, func(t *testing.T) {
			d, err := loadDemandForecaster()
			if err != nil {
				t.Fatal(err)
			}
			ch, f := demandTestInput(d)
			now := time.Unix(0, 0)
			assoc := associationStamp{bootNS: 1}
			for i := 1; i <= 3; i++ {
				if got := d.observe(ch, d.scope.peer, i, now.Add(time.Duration(i)*2*time.Second), f, true, assoc, nil); (got != nil) != (i == 3) {
					t.Fatal("initial lag")
				}
			}
			seq, at, ready := 4, now.Add(8*time.Second), true
			switch scenario {
			case "scope":
				ch.WidthMHz = 80
			case "absent_counter":
				f[22] = 0
			case "rejoin":
				assoc.bootNS = 2
			case "ifindex":
				ch.Ifindex++
			case "sequence":
				seq++
			case "cadence":
				at = at.Add(time.Second)
			case "warmup":
				ready = false
			}
			if d.observe(ch, d.scope.peer, seq, at, f, ready, assoc, nil) != nil {
				t.Fatal("unsupported score")
			}
		})
	}
}

func TestServiceDemandComparableTelemetry(t *testing.T) {
	d, err := loadDemandForecaster()
	if err != nil {
		t.Fatal(err)
	}
	ch, f := demandTestInput(d)
	ch.Name = "guest-ap"
	ch.Ifindex = 12
	ch.Wiphy = 1
	ch.FreqMHz = 5745
	ch.WidthMHz = 80
	peer := [6]byte{2, 1, 2, 3, 4, 5}
	for i := 1; i <= 9; i++ {
		if i == 4 {
			peer[5]++
		}
		if i == 7 {
			f[23] = 0
		} // neutralized retry fraction is unusable
		if i == 8 {
			f[23] = 256
		}
		result := d.observe(ch, peer, i, time.Unix(int64(i*2), 0), f, true, associationStamp{}, nil)
		expect := i == 3 || i == 6
		if (result != nil) != expect || (result != nil && result.Profile != "unvalidated_shadow") {
			t.Fatalf("sequence %d advisory %+v", i, result)
		}
	}
	ch.Type = nl80211.InterfaceTypeStation
	if d.observe(ch, peer, 10, time.Unix(20, 0), f, true, associationStamp{}, nil) != nil {
		t.Fatal("unsupported station role")
	}
}

var benchmarkDemand *demandAdvice

func BenchmarkServiceDemand(b *testing.B) {
	d, err := loadDemandForecaster()
	if err != nil {
		b.Fatal(err)
	}
	ch, f := demandTestInput(d)
	start := time.Unix(0, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchmarkDemand = d.observe(ch, d.scope.peer, i+1, start.Add(time.Duration(i)*2*time.Second), f, true, associationStamp{bootNS: 1}, nil)
	}
}

func TestDemandTrafficRequiresContinuousMeasuredAssociation(t *testing.T) {
	for _, scenario := range []string{"same", "missing_retry", "new_peer", "rejoin", "unknown_association", "missed_row", "different_ifindex", "different_frequency", "time_back", "late"} {
		t.Run(scenario, func(t *testing.T) {
			d, err := loadDemandForecaster()
			if err != nil {
				t.Fatal(err)
			}
			ch, f := demandTestInput(d)
			peer := d.scope.peer
			stamp := associationStamp{seconds: 70}
			prev := predict.ObservationV2{Observation: predict.Observation{TXBytes: 125, RXBytes: 250, TXBytesBits: 64, RXBytesBits: 32}, HasTXBytes: true, HasRXBytes: true}
			second := prev
			second.TXBytes += 3_750_000
			second.RXBytes += 7_500_000
			start := time.Unix(1, 0)
			if scenario == "unknown_association" {
				stamp.seconds = 0
			}
			d.observe(ch, peer, 1, start, f, false, stamp, []predict.ObservationV2{prev})
			if d.traffic != nil {
				t.Fatal("first sample claims interval")
			}
			at, seq := start.Add(2*time.Second), 2
			if stamp.available() {
				stamp.seconds += 2
			}
			switch scenario {
			case "new_peer":
				peer[5]++
			case "rejoin":
				stamp.seconds = 1
			case "missed_row":
				seq++
			case "different_ifindex":
				ch.Ifindex++
			case "different_frequency":
				ch.FreqMHz = 5745
			case "time_back":
				at = start.Add(-time.Second)
			case "late":
				at = start.Add(12 * time.Second)
			case "missing_retry":
				f[23] = 0
			}
			advice := d.observe(ch, peer, seq, at, f, false, stamp, []predict.ObservationV2{prev, second})
			if advice != nil {
				t.Fatal("meter unexpectedly enabled a forecast")
			}
			if scenario == "same" || scenario == "missing_retry" {
				if d.traffic == nil || d.traffic.TX.BitsPerSecond != 15_000_000 || d.traffic.RX.BitsPerSecond != 30_000_000 {
					t.Fatalf("raw counter telemetry %+v", d.traffic)
				}
			} else if d.traffic != nil {
				t.Fatalf("interval crossed %s", scenario)
			}
		})
	}
	data, err := json.Marshal(predictSampleRow{RF: json.RawMessage("null")})
	if err != nil || strings.Contains(string(data), "station_traffic") {
		t.Fatal("legacy row must retain its original shape", err)
	}
}
