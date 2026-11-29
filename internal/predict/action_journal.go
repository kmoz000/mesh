package predict

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// actionJournal is the full-ownership coverage contract used for learning.
// The daemon emits a narrower record of its own parent calls; unknown platform
// or external actions always prevent it from satisfying this contract.
type actionJournal struct {
	Scope           string  `json:"scope"`
	ExternalOwners  string  `json:"external_owners"`
	Origin          string  `json:"origin"`
	Version         uint16  `json:"version"`
	BootID          string  `json:"boot_id"`
	LinkID          string  `json:"link_id"`
	Radio           uint8   `json:"radio"`
	PeerMAC         string  `json:"peer_mac"`
	Interface       string  `json:"interface"`
	Source          string  `json:"source"`
	Target          string  `json:"target"`
	CoverageStartMs float64 `json:"coverage_start_uptime_ms"`
	CoverageEndMs   float64 `json:"coverage_end_uptime_ms"`
	FirstSequence   uint64  `json:"first_sequence"`
	LastSequence    uint64  `json:"last_sequence"`
	Complete        bool    `json:"complete"`
	Events          []struct {
		Sequence uint64  `json:"sequence"`
		AtMs     float64 `json:"at_uptime_ms"`
		Action   string  `json:"action"`
	} `json:"events"`
}

func verifyActionJournal(raw []byte, p ShadowProposal, probe verifiedProbe) (string, error) {
	if len(raw) < 100 || len(raw) > 65536 {
		return "", errors.New("predict: action journal missing or outside bound")
	}
	var j actionJournal
	if err := json.Unmarshal(raw, &j); err != nil {
		return "", err
	}
	if j.Origin != "local_action_journal" || j.Version != 2 || !j.Complete ||
		j.Scope != "all_link_actions" || j.ExternalOwners != "covered" ||
		j.BootID != p.BootID || j.LinkID != p.LinkID || j.Radio != p.Radio ||
		j.PeerMAC != p.PeerMAC || j.Interface != p.Interface || j.Source != p.Source || j.Target != p.Target ||
		math.IsNaN(j.CoverageStartMs) || math.IsNaN(j.CoverageEndMs) ||
		j.CoverageStartMs > p.AtUptimeMs-p.UptimeErrorMs || j.CoverageEndMs < probe.EndMs ||
		j.CoverageStartMs < 0 || j.CoverageEndMs < j.CoverageStartMs ||
		j.FirstSequence == 0 || j.LastSequence < j.FirstSequence || j.Events == nil || len(j.Events) != 0 {
		return "", errors.New("predict: action-free journal coverage, identity or sequence invalid")
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum), nil
}
