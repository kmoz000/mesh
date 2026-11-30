package predict

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

type probeSample struct {
	Sequence      uint64   `json:"sequence"`
	SentAt        string   `json:"sent_at"`
	SentUptimeMs  float64  `json:"sent_uptime_ms"`
	ReplyUptimeMs *float64 `json:"reply_uptime_ms"`
	Error         string   `json:"error"`
}
type probeDocument struct {
	EvidenceMode        string        `json:"evidence_mode"`
	EvidenceComplete    bool          `json:"evidence_complete"`
	RouteVerifiedStart  bool          `json:"route_verified_start"`
	RouteVerifiedEnd    bool          `json:"route_verified_end"`
	BootIDEnd           string        `json:"boot_id_end"`
	RunSequence         uint64        `json:"run_sequence"`
	UptimeAnchorErrorMs float64       `json:"uptime_anchor_error_ms"`
	Source              string        `json:"source"`
	Target              string        `json:"target"`
	Interface           string        `json:"interface"`
	BootID              string        `json:"boot_id"`
	ReplyWaitMs         float64       `json:"reply_wait_ms"`
	IntervalMs          int           `json:"interval_ms"`
	Sent                int           `json:"sent"`
	Transmitted         int           `json:"transmitted"`
	Received            int           `json:"received"`
	Lost                int           `json:"lost"`
	TimingValid         bool          `json:"timing_valid"`
	SchedulerMisses     int           `json:"scheduler_misses"`
	LateReplies         int           `json:"late_replies"`
	Samples             []probeSample `json:"samples"`
}
type verifiedProbe struct {
	StartMs, EndMs, OutageMs float64
	AnchorErrorMs            float64
	RunSequence              uint64
	Outage                   bool
	LossCount                int
	EndUTC                   time.Time
	SHA256                   string
}

type deterministicEvent struct {
	Type             string  `json:"type"`
	Target           string  `json:"target"`
	UptimeErrorMs    float64 `json:"uptime_error_ms"`
	Features         []int16 `json:"features_q8_8"`
	Origin           string  `json:"origin"`
	BootID           string  `json:"boot_id"`
	LinkID           string  `json:"link_id"`
	Radio            uint8   `json:"radio"`
	PeerMAC          string  `json:"peer_mac"`
	Interface        string  `json:"interface"`
	Source           string  `json:"source"`
	Sequence         uint64  `json:"sequence"`
	ObservedUptimeMs float64 `json:"observed_uptime_ms"`
	Severity         uint8   `json:"severity"`
	HighConfidence   bool    `json:"high_confidence"`
}

func verifyDeterministicEvent(raw []byte, p ShadowProposal) (string, error) {
	if len(raw) == 0 || len(raw) > 8192 {
		return "", errors.New("predict: deterministic event evidence missing")
	}
	var event deterministicEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		return "", err
	}
	if event.Type != "predict_v2_deterministic_evidence" || event.Origin != "local_rules" ||
		event.BootID != p.BootID || event.LinkID != p.LinkID || event.Radio != p.Radio ||
		event.PeerMAC != p.PeerMAC || event.Interface != p.Interface || event.Source != p.Source ||
		event.Target != p.Target || event.Sequence != p.Sequence || event.ObservedUptimeMs != p.AtUptimeMs ||
		event.UptimeErrorMs != p.UptimeErrorMs || !slices.Equal(event.Features, p.Features[:]) ||
		event.Severity != p.DeterministicSeverity || !event.HighConfidence || !p.DeterministicHighConfidence {
		return "", errors.New("predict: deterministic event does not match local proposal")
	}
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("%x", digest), nil
}

func verifyProbe(raw []byte, p ShadowProposal) (verifiedProbe, error) {
	if len(raw) < 100 || len(raw) > 16<<20 {
		return verifiedProbe{}, errors.New("predict: probe bytes outside bound")
	}
	var doc probeDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return verifiedProbe{}, err
	}
	if doc.EvidenceMode != "adaptation_v1" || !doc.EvidenceComplete || !doc.RouteVerifiedStart || !doc.RouteVerifiedEnd ||
		doc.BootIDEnd != doc.BootID || doc.RunSequence == 0 || doc.UptimeAnchorErrorMs <= 0 || doc.UptimeAnchorErrorMs > 1000 ||
		doc.BootID != p.BootID || doc.Source != p.Source || doc.Target != p.Target || doc.Interface != p.Interface || doc.IntervalMs != 100 || doc.ReplyWaitMs <= 0 || doc.ReplyWaitMs > 1000 || !doc.TimingValid || doc.SchedulerMisses != 0 || doc.LateReplies != 0 || len(doc.Samples) < 150 || len(doc.Samples) > 600 || doc.Sent != len(doc.Samples) {
		return verifiedProbe{}, errors.New("predict: probe identity, cadence or scheduling invalid")
	}
	transmitted, received := 0, 0
	firstOutage := -1.0
	run := 0
	var last float64
	var lastUTC time.Time
	for i, s := range doc.Samples {
		if s.Sequence != uint64(i+1) || (i > 0 && (s.SentUptimeMs <= last || s.SentUptimeMs-last < 50 || s.SentUptimeMs-last > 150)) || s.SentUptimeMs < 0 || s.Error != "" {
			return verifiedProbe{}, fmt.Errorf("predict: probe sample %d invalid or locally failed", i+1)
		}
		parsed, err := time.Parse(time.RFC3339Nano, s.SentAt)
		if err != nil || (i > 0 && !parsed.After(lastUTC)) {
			return verifiedProbe{}, errors.New("predict: probe UTC ordering invalid")
		}
		lastUTC = parsed
		last = s.SentUptimeMs
		transmitted++
		if s.ReplyUptimeMs != nil {
			if *s.ReplyUptimeMs < s.SentUptimeMs || *s.ReplyUptimeMs-s.SentUptimeMs > doc.ReplyWaitMs {
				return verifiedProbe{}, errors.New("predict: reply outside measured response deadline")
			}
			received++
			if run >= 3 && firstOutage < 0 {
				firstOutage = doc.Samples[i-run].SentUptimeMs
			}
			run = 0
		} else {
			run++
		}
	}
	if run >= 3 {
		return verifiedProbe{}, errors.New("predict: probe ended during uncensored outage")
	}
	if doc.Transmitted != transmitted || doc.Received != received || doc.Lost != transmitted-received {
		return verifiedProbe{}, errors.New("predict: probe summary disagrees with samples")
	}
	digest := sha256.Sum256(raw)
	if float64(doc.RunSequence) > doc.Samples[0].SentUptimeMs+100 || float64(doc.RunSequence) < doc.Samples[0].SentUptimeMs-100 {
		return verifiedProbe{}, errors.New("predict: probe sequence not bound to kernel uptime")
	}
	return verifiedProbe{AnchorErrorMs: doc.UptimeAnchorErrorMs, StartMs: doc.Samples[0].SentUptimeMs, EndMs: last, OutageMs: firstOutage, Outage: firstOutage >= 0, LossCount: transmitted - received, EndUTC: lastUTC, RunSequence: doc.RunSequence, SHA256: fmt.Sprintf("%x", digest)}, nil
}
