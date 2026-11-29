package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	stats = strings.Replace(stats, "\nSTA[", "\nlimit_mbps: 30 Mbps\nSTA[", 1)
	stats = strings.Replace(stats, "active: 1", "active: 1\nlimit_mbps: 30 Mbps\nquota bytes: 251658", 1)
	if err := os.WriteFile(filepath.Join(base, "stats"), []byte(stats), 0600); err != nil {
		t.Fatal(err)
	}
	r = testQSDKStatusAt(t, root).Radios[0]
	if r.LimitMbps != 5000 || r.Groups[0].ID != 0 || r.Groups[0].Limit == nil || *r.Groups[0].Limit != 30 ||
		r.Stations[0].MAC != "00:03:7f:12:1b:1b" || r.Stations[0].Limit == nil || *r.Stations[0].Limit != 30 ||
		r.Stations[0].Quota == nil || *r.Stations[0].Quota != 251658 {
		t.Fatalf("lost driver-reported peer limit independent of radio cfg: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(base, "stats"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := testQSDKStatusAt(t, root)
	if !bad.Available || bad.ReadErrors != 1 || len(bad.Radios) != 0 {
		t.Fatalf("malformed driver status: %+v", bad)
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
