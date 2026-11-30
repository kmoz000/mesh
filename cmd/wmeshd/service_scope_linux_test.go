package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
)

func TestFieldServiceHeadProfile(t *testing.T) {
	path := "../../docs/validation/evidence/t2-congestion-transfer-2026-11-30/congestion.bundle"
	bundle, err := predict.LoadModelBundle(path)
	if err != nil || bundle == nil || !bundle.ServiceAdvisory {
		t.Fatalf("legacy field weights unrecognized: %v", err)
	}
	net, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		t.Fatal(err)
	}
	scope := loadServiceScope(path, bundle, net)
	if scope == nil || scope.unavailable != "" {
		t.Fatal("archived measurement profile did not load", scope)
	}
	channel := nl80211.Interface{Ifindex: 61, Name: "wmbh0", Wiphy: 3, Type: nl80211.InterfaceTypeAP, HaveFreq: true, FreqMHz: 6595, WidthMHz: 160}
	peer := [6]byte{0, 3, 0x7f, 0x12, 0x1b, 0x1b}
	if why := scope.reason(channel, 3, 61, "wmbh0", peer, 995); why != "" {
		t.Fatal(why)
	}
	for _, name := range []string{"peer", "role", "frequency", "width", "mask", "wrong_ifindex", "unknown_frequency", "unknown_width"} {
		t.Run(name, func(t *testing.T) {
			ch, mac, mask := channel, peer, uint16(995)
			switch name {
			case "peer":
				mac[1]++
			case "role":
				ch.Type = nl80211.InterfaceTypeStation
			case "frequency":
				ch.FreqMHz = 5745
			case "width":
				ch.WidthMHz = 80
			case "mask":
				mask = 3
			case "wrong_ifindex":
				ch.Ifindex++
			case "unknown_frequency":
				ch.HaveFreq = false
			case "unknown_width":
				ch.WidthMHz = 0
			}
			if scope.reason(ch, 3, 61, "wmbh0", mac, mask) == "" {
				t.Fatal("out-of-profile scored")
			}
		})
	}
	tmp := filepath.Join(t.TempDir(), "renamed.bundle")
	if got := loadServiceScope(tmp, bundle, net); got == nil || got.unavailable != "service_profile_unavailable" {
		t.Fatal("unscoped renamed head could score")
	}
	bad := scope.profile
	bad.Weights = "different model"
	raw, _ := json.Marshal(bad)
	if err := os.WriteFile(tmp+".scope.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadServiceScope(tmp, bundle, net); got == nil || got.unavailable != "service_profile_invalid" {
		t.Fatal("accepted wrong weight binding")
	}
	base, err := predict.BuiltinRuleStudentBundle()
	if err != nil {
		t.Fatal(err)
	}
	if got := loadServiceScope(tmp, base, nil); got != nil {
		t.Fatal("unprofiled RF base treated as service head")
	}

	// Exercise the common daemon/sampler scoring path. Neither current-band
	// data after a single mismatched row nor stale inputs may fill its window.
	var trace bytes.Buffer
	h := linkHealthTracker{shadow: bundle, shadowModel: net, shadowTrace: &trace, serviceScope: scope}
	s := nlwifi.Station{MAC: peer, HaveTx: true, HaveRx: true, HaveSignal: true, HaveInactive: true, SignalDBm: -40, HaveTxPackets: true,
		HaveTxRetries: true, HaveTxFailed: true, HaveTxBytes: true, HaveRxBytes: true, TxBytesBits: 64, RxBytesBits: 64, TxBitrate100kbps: 20000, RxBitrate100kbps: 20000}
	now := time.Unix(2000, 0)
	for i := 0; i < 20; i++ {
		now = now.Add(2 * time.Second)
		s.TxPackets += 30
		s.TxBytes += 9000
		s.RxBytes += 13000
		ch := channel
		if i == 10 {
			ch.FreqMHz = 5745
			ch.WidthMHz = 80
		}
		trace.Reset()
		h.observeStationOnChannel(3, s, nil, now, "wmbh0", 61, ch)
		var row struct {
			Purpose    string    `json:"model_purpose"`
			Available  bool      `json:"score_available"`
			Reason     string    `json:"score_reason"`
			Prediction *uint8    `json:"predicted_class"`
			Logits     *[3]int32 `json:"logits_q8_8"`
		}
		if err := json.Unmarshal(trace.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		want := (i >= 8 && i < 10) || i >= 18
		if row.Purpose != "service_congestion_advisory" || row.Available != want || (row.Prediction != nil) != want || (row.Logits != nil) != want ||
			(i == 10 && row.Reason != "service_profile_mismatch") {
			t.Fatalf("row %d: %+v", i, row)
		}
	}
	// The daemon obtains its own interface snapshot. A different peer must
	// abstain even if the caller provides an otherwise eligible interface.
	s.MAC = [6]byte{6, 3, 127, 18, 70, 70}
	for i := 0; i < 9; i++ {
		now = now.Add(2 * time.Second)
		trace.Reset()
		h.observeStationGeneration(3, s, nil, now, "wmbh0", 61)
	}
	var agentRow struct {
		Reason    string `json:"score_reason"`
		Predicted *uint8 `json:"predicted_class"`
	}
	if err := json.Unmarshal(trace.Bytes(), &agentRow); err != nil || agentRow.Reason != "service_profile_mismatch" || agentRow.Predicted != nil {
		t.Fatalf("agent emitted outside tested peer: %+v, err=%v", agentRow, err)
	}

}
