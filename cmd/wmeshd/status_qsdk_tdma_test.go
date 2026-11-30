package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

type qsdkStatusView struct {
	Kind       string `json:"kind"`
	ReadOnly   bool   `json:"read_only"`
	Available  bool   `json:"available"`
	ReadErrors int    `json:"read_errors"`
	Radios     []struct {
		Radio  string `json:"radio"`
		Groups []struct {
			ID    int     `json:"group_id"`
			Limit *uint32 `json:"limit_mbps"`
		} `json:"groups"`
		Stations []struct {
			MAC   string  `json:"mac"`
			Limit *uint32 `json:"limit_mbps"`
			Quota *uint64 `json:"quota_bytes"`
		} `json:"stations"`
		Enabled              bool   `json:"enabled"`
		LimitMbps            int    `json:"limit_mbps"`
		SlotMS               int    `json:"slot_ms"`
		VAPCount             int    `json:"vap_count"`
		StationCount         int    `json:"station_count"`
		ActiveStationCount   int    `json:"active_station_count"`
		TXDroppedPackets     uint64 `json:"tx_dropped_packets"`
		RXDroppedPackets     uint64 `json:"rx_dropped_packets"`
		DropCountersComplete bool   `json:"drop_counters_complete"`
	} `json:"radios"`
}

func decodeQSDKStatus(t *testing.T, raw []byte) qsdkStatusView {
	t.Helper()
	var doc struct {
		QSDK qsdkStatusView `json:"qsdk_tdma"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode status: %v: %s", err, raw)
	}
	return doc.QSDK
}

func testQSDKStatusAt(t *testing.T, root string) qsdkStatusView {
	t.Helper()
	w := &jsonWriter{}
	w.open("", '{')
	writeQSDKTDMAStatusAt(w, root)
	w.close('}')
	return decodeQSDKStatus(t, w.b)
}

func TestQSDKTDMAStatusPresentAndAbsent(t *testing.T) {
	root := t.TempDir()
	missing := testQSDKStatusAt(t, filepath.Join(root, "absent"))
	if missing.Available || missing.ReadErrors != 0 || len(missing.Radios) != 0 || missing.Kind != "qsdk_driver_radio_slots" || !missing.ReadOnly {
		t.Fatalf("absent debugfs: %+v", missing)
	}
	base := filepath.Join(root, "wifi2")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := "tdma switch[0/1]: 1\ngroup policy[0-1]: 0\nlimit speed[1~10240]: 5000 Mbps\ntime slot[1~64]: 10 ms\nguard[0~10]: 0 ms\ntime slot cnt[1~1000]: 10\n"
	stats := "vap count: 2\nround ms: 10\ngroup id map: 0x1\n--------------group 0----------------\nSTA[00:03:7f:12:1b:1b] BSSID[02:03:7f:12:dd:df]:\nactive: 1\ntx queue:\n drop pkts: 0\nrx queue:\n drop pkts: 3\n"
	if err := os.WriteFile(filepath.Join(base, "cfg"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "stats"), []byte(stats), 0600); err != nil {
		t.Fatal(err)
	}
	got := testQSDKStatusAt(t, root)
	if !got.Available || got.ReadErrors != 0 || len(got.Radios) != 1 {
		t.Fatalf("present debugfs: %+v", got)
	}
	r := got.Radios[0]
	if r.Radio != "wifi2" || !r.Enabled || r.LimitMbps != 5000 || r.SlotMS != 10 || r.VAPCount != 2 || r.StationCount != 1 || r.ActiveStationCount != 1 || r.TXDroppedPackets != 0 || r.RXDroppedPackets != 3 || !r.DropCountersComplete {
		t.Fatalf("radio summary: %+v", r)
	}
	if len(r.Groups) != 1 || r.Groups[0].Limit != nil || len(r.Stations) != 1 || r.Stations[0].Limit != nil || r.Stations[0].Quota != nil {
		t.Fatalf("absent group/station fields confused with observed zero: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(base, "stats"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := testQSDKStatusAt(t, root)
	if !bad.Available || bad.ReadErrors != 1 || len(bad.Radios) != 0 {
		t.Fatalf("malformed driver status: %+v", bad)
	}
}

func TestT2NativeWDSCapacityReadbacks(t *testing.T) {
	fixtures := filepath.Join("..", "..", "docs", "validation", "evidence", "t2-native-wds-capacity-root-2026-11-29")
	for _, test := range []struct {
		phase              string
		radio, peer, quota int
	}{
		{"live-raise", 5000, 30, 251658},
		{"fresh-raise", 5000, 5000, 41943040},
		{"restored-empty", 30, 0, 0},
	} {
		t.Run(test.phase, func(t *testing.T) {
			root := t.TempDir()
			radio := filepath.Join(root, "wifi1")
			if err := os.Mkdir(radio, 0700); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{"cfg", "stats"} {
				raw, err := os.ReadFile(filepath.Join(fixtures, test.phase+"-"+file+".txt"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(radio, file), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			status := testQSDKStatusAt(t, root)
			if status.ReadErrors != 0 || len(status.Radios) != 1 || status.Radios[0].LimitMbps != test.radio {
				t.Fatalf("radio readback: %+v", status)
			}
			r := status.Radios[0]
			if test.peer == 0 {
				if len(r.Stations) != 0 || len(r.Groups) != 0 {
					t.Fatalf("stale driver entries: %+v", r)
				}
				return
			}
			if len(r.Groups) != 1 || r.Groups[0].Limit == nil || int(*r.Groups[0].Limit) != test.peer ||
				len(r.Stations) != 1 || r.Stations[0].MAC != "06:03:7f:12:46:46" ||
				r.Stations[0].Limit == nil || int(*r.Stations[0].Limit) != test.peer ||
				r.Stations[0].Quota == nil || int(*r.Stations[0].Quota) != test.quota {
				t.Fatalf("station and group readback: %+v", r)
			}
		})
	}
}

func TestQSDKTDMASectionIncludedInBothRoles(t *testing.T) {
	now := time.Date(2026, 11, 28, 22, 0, 0, 0, time.UTC)
	controller := controllerStatusJSON(wmproto.NodeID{}, wmproto.NetworkID{}, nil, 0, nil, transport.Features{}, now, now, nil, nil, nil, nil)
	agent := agentStatusJSON(agentStatus{}, now, now, nil, nil, nil)
	for _, raw := range [][]byte{controller, agent} {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if _, ok := doc["qsdk_tdma"]; !ok {
			t.Fatalf("missing QSDK TDMA status: %s", raw)
		}
	}
}
