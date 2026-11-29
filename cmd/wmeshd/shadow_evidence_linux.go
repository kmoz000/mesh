//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/iproute"
	"wantasticmesh/internal/predict"
)

// shadowEvidenceBinding is checked against the current interface and route
// for every event. A configured address alone is never evidence of a path.
type shadowEvidenceBinding struct {
	source string
	target string
}

func (b shadowEvidenceBinding) verified(ifname string) bool {
	if ifname == "" || net.ParseIP(b.source).To4() == nil || net.ParseIP(b.target).To4() == nil || b.source == b.target {
		return false
	}
	device, err := net.InterfaceByName(ifname)
	if err != nil {
		return false
	}
	addrs, err := device.Addrs()
	if err != nil {
		return false
	}
	found := false
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		if err == nil && ip.String() == b.source {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	route, err := exec.CommandContext(ctx, "ip", "-4", "route", "get", b.target, "from", b.source).Output()
	if err != nil {
		return false
	}
	return iproute.MatchesLookup(string(route), ifname, b.source, b.target)
}

func kernelUptimeAt(observed time.Time) (float64, float64, error) {
	if observed.IsZero() {
		return 0, 0, errors.New("missing observation clock")
	}
	start := time.Now()
	buf, err := os.ReadFile("/proc/uptime")
	end := time.Now()
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(buf))
	if len(fields) == 0 {
		return 0, 0, errors.New("empty kernel uptime")
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || seconds < 0 {
		return 0, 0, errors.New("invalid kernel uptime")
	}
	// /proc/uptime is centisecond rounded. Include scheduling delay from the
	// station observation and the read bracket; reject stale snapshots.
	uncertainty := end.Sub(observed).Milliseconds() + end.Sub(start).Milliseconds() + 10
	if uncertainty < 0 || uncertainty > 1000 {
		return 0, 0, errors.New("stale station observation")
	}
	return seconds*1000 - float64(end.Sub(observed).Milliseconds()), float64(uncertainty), nil
}

type shadowEvidenceRecord struct {
	Type               string             `json:"type"`
	Origin             string             `json:"origin"`
	BootID             string             `json:"boot_id"`
	LinkID             string             `json:"link_id"`
	Radio              uint8              `json:"radio"`
	PeerMAC            string             `json:"peer_mac"`
	Interface          string             `json:"interface"`
	Source             string             `json:"source"`
	Target             string             `json:"target"`
	Sequence           uint64             `json:"sequence"`
	ObservedUptimeMs   float64            `json:"observed_uptime_ms"`
	UptimeErrorMs      float64            `json:"uptime_error_ms"`
	Severity           uint8              `json:"severity"`
	RuleBits           uint8              `json:"rule_bits"`
	HighConfidence     bool               `json:"high_confidence"`
	ReadinessReason    string             `json:"readiness_reason"`
	Features           predict.FeaturesV2 `json:"features_q8_8"`
	GPSAvailable       *bool              `json:"gps_available,omitempty"`
	AttackStatus       string             `json:"attack_status"`
	OutcomeStatus      string             `json:"outcome_status"`
	ActionJournalEpoch string             `json:"action_journal_epoch,omitempty"`
	ActionJournalState string             `json:"action_journal_state"`
}

const maxV2EvidenceRows = 256

func (h *linkHealthTracker) emitShadowEvidence(radio uint8, peer [6]byte, ifname string, now time.Time, state *linkHealthState, rules predict.RuleResult) {
	if h.evidenceTrace == nil || h.evidenceRows >= maxV2EvidenceRows || state == nil {
		return
	}
	h.evidenceRows++
	peerText := fmt.Sprintf("%02x%02x%02x%02x%02x%02x", peer[0], peer[1], peer[2], peer[3], peer[4], peer[5])
	record := shadowEvidenceRecord{Type: "predict_v2_deterministic_evidence", Origin: "local_rules", BootID: h.kernelBoot,
		LinkID: fmt.Sprintf("radio%d/%s/%s", radio, peerText, ifname), Radio: radio, PeerMAC: peerText,
		Interface: ifname, Sequence: h.evidenceRows, Severity: rules.Severity, RuleBits: rules.Triggered,
		Features: state.v2Features, AttackStatus: "unknown", OutcomeStatus: "not_observed",
		ActionJournalState: "not_verified", ReadinessReason: "independent_outcome_and_attack_provenance_unavailable"}
	if h.parentActions != nil {
		record.ActionJournalEpoch = h.parentActions.Epoch()
		record.ActionJournalState = "in_process_parent_trial_only"
	}
	if uptime, uncertainty, err := kernelUptimeAt(now); err == nil {
		record.ObservedUptimeMs, record.UptimeErrorMs = uptime, uncertainty
	} else {
		record.ReadinessReason = "kernel_uptime_unavailable"
	}
	if h.evidenceBinding.verified(ifname) {
		record.Source, record.Target = h.evidenceBinding.source, h.evidenceBinding.target
	} else if record.ReadinessReason == "independent_outcome_and_attack_provenance_unavailable" {
		record.ReadinessReason = "source_route_unverified"
	}
	// The daemon lacks an independent 100 ms traffic outcome, an RF attack
	// attestation and an action journal covering all independent owners. This event is a local
	// deterministic observation, never a pseudo-label for Apply.
	record.HighConfidence = false
	_ = json.NewEncoder(h.evidenceTrace).Encode(record)
}
