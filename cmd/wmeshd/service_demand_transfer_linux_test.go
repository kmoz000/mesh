//go:build linux

package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"os"
	"testing"
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/predict"
)

// Exercise the shipping scorer against a second radio role instance. Each AP
// lifecycle starts empty, on a different PHY, peer and band from development.
func TestServiceDemandExternalAPReplay(t *testing.T) {
	const base = "../../docs/validation/evidence/"
	var report struct {
		Segments []struct {
			Interface string `json:"iface"`
			Ifindex   int    `json:"ifindex"`
			Raw       int
			Rows      []struct {
				Seq       int
				Score     float64
				Decisions struct {
					Warning bool `json:"causal_logistic"`
				}
			}
		} `json:"per_segment"`
	}
	summary, err := os.ReadFile(base + "t2-demand-transfer5-2026-11-30/result.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(summary, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Segments) != 2 {
		t.Fatal("missing AP generations")
	}
	source, err := os.Open(base + "t2-ai-real-5g-client-2026-11-30/relay-raw.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	compressed, err := gzip.NewReader(source)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	archive := tar.NewReader(compressed)
	segments, eligible := 0, 0
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var index int
		switch header.Name {
		case "ca-ai-fade/s1.jsonl":
			index = 0
		case "ca-ai-fade/s2.jsonl":
			index = 1
		default:
			continue
		}
		seg := report.Segments[index]
		segments++
		scorer, err := loadDemandForecaster()
		if err != nil {
			t.Fatal(err)
		}
		peer := [6]byte{0x0e, 3, 0x7f, 0x12, 0x41, 0x41}
		ch := nl80211.Interface{Name: seg.Interface, Ifindex: seg.Ifindex, Wiphy: 2, Type: nl80211.InterfaceTypeAP, HaveFreq: true, FreqMHz: 5745, WidthMHz: 80}
		scanned, compared := 0, 0
		lines := bufio.NewScanner(archive)
		for lines.Scan() {
			var row struct {
				Uptime int64 `json:"uptime_ms"`
				RF     struct {
					Sequence int                `json:"trace_sequence"`
					Features predict.FeaturesV2 `json:"features_q8_8"`
					Ready    bool               `json:"score_available"`
				}
			}
			if err := json.Unmarshal(lines.Bytes(), &row); err != nil {
				t.Fatal(err)
			}
			scanned++
			advice := scorer.observe(ch, peer, row.RF.Sequence, time.UnixMilli(row.Uptime), row.RF.Features, row.RF.Ready, associationStamp{}, nil)
			expected := compared < len(seg.Rows) && seg.Rows[compared].Seq == row.RF.Sequence
			if expected != (advice != nil) {
				t.Fatalf("AP %s row %d availability mismatch", ch.Name, row.RF.Sequence)
			}
			if advice == nil {
				continue
			}
			want := seg.Rows[compared]
			if advice.Profile != "unvalidated_shadow" || math.Abs(advice.Score-want.Score) > 1e-12 || advice.Warning != want.Decisions.Warning {
				t.Fatalf("AP %s row %d Go %+v", ch.Name, row.RF.Sequence, advice)
			}
			compared++
		}
		if err := lines.Err(); err != nil {
			t.Fatal(err)
		}
		if scanned != seg.Raw || compared != len(seg.Rows) {
			t.Fatal("incomplete segment")
		}
		eligible += compared
	}
	if segments != 2 || eligible != 49 {
		t.Fatalf("segments %d, forecasts %d", segments, eligible)
	}
}
