//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
)

func TestShadowEvidenceFromRulesIsUnlabelledAndSourceBound(t *testing.T) {
	var trace bytes.Buffer
	h := &linkHealthTracker{evidenceTrace: &trace, kernelBoot: "kernel-boot-test"}
	now := time.Now()
	s := nlwifi.Station{MAC: [6]byte{2, 3, 127, 18, 221, 223}, SignalDBm: -50,
		TxBitrate100kbps: 64000, RxBitrate100kbps: 48000,
		HaveSignal: true, HaveTx: true, HaveRx: true, HaveTxPackets: true,
		HaveTxRetries: true, HaveTxFailed: true, HaveTxBytes: true, HaveRxBytes: true,
		TxBytesBits: 32, RxBytesBits: 32}
	for i := 0; i < 8; i++ {
		s.TxPackets += 20
		s.TxBytes += 2000
		s.RxBytes += 2000
		if flags := h.observeOnInterface(3, s, nil, now.Add(time.Duration(i-7)*time.Second), "wmbhsta0"); flags != 0 {
			t.Fatalf("evidence changed live flags at sample %d: %x", i, flags)
		}
	}
	var event shadowEvidenceRecord
	if err := json.Unmarshal(bytes.TrimSpace(trace.Bytes()), &event); err != nil {
		t.Fatal(err)
	}
	if event.Origin != "local_rules" || event.BootID != "kernel-boot-test" || event.Radio != 3 ||
		event.PeerMAC != "02037f12dddf" || event.Interface != "wmbhsta0" || event.Sequence != 1 ||
		event.Severity != predict.SeverityHealthy || event.HighConfidence || event.Source != "" || event.Target != "" ||
		event.ReadinessReason != "source_route_unverified" || event.OutcomeStatus != "not_observed" ||
		event.AttackStatus != "unknown" || event.ActionJournalState != "not_verified" || event.ObservedUptimeMs <= 0 {
		t.Fatalf("unqualified event became a label: %+v", event)
	}
	// Loss of a required deterministic counter invalidates the evidence
	// window. It cannot be treated as zero retry or a healthy pseudo-label.
	s.HaveTxRetries = false
	s.TxPackets += 20
	h.observeOnInterface(3, s, nil, now.Add(time.Second), "wmbhsta0")
	if bytes.Count(trace.Bytes(), []byte("predict_v2_deterministic_evidence")) != 1 {
		t.Fatalf("missing counter emitted new evidence: %s", trace.String())
	}
}

func TestShadowEvidenceRouteFieldExact(t *testing.T) {
	fields := []string{"192.0.2.2", "from", "192.0.2.1", "dev", "wmbhsta0", "src", "192.0.2.1"}
	if routeField(fields, "dev") != "wmbhsta0" || routeField(fields, "src") != "192.0.2.1" || routeField(fields, "missing") != "" {
		t.Fatal("route parser accepted wrong key")
	}
}
