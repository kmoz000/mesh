package coord

import (
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// CandidatePathEvidence joins authenticated radio reports, a trusted AP
// readback, and one agent's scan-cache observation. Verified means the caller
// checked those sources and their node ownership; it is not forwarding proof.
// Reported widths and MLO flags are observations, not eligibility thresholds.
type CandidatePathEvidence struct {
	Child, Parent                 wmproto.NodeID
	ChildRadios, ParentRadios     []wmproto.RadioRecord
	ChildReportAt, ParentReportAt time.Time
	ParentAP                      pathtelemetry.APBSS
	ParentAPAt                    time.Time
	Candidate                     pathtelemetry.Candidate
	CandidateReportAt             time.Time
	Verified                      bool
}

// EligibleCandidatePath returns an advisory child-to-parent edge only when
// current reported capabilities and identities agree. It does not authorize
// association, routing, regulatory channel use, or a path directive.
func EligibleCandidatePath(now time.Time, maxAge time.Duration, e CandidatePathEvidence) (PathEdge, bool) {
	if now.IsZero() || maxAge <= 0 || !e.Verified ||
		e.Child == (wmproto.NodeID{}) || e.Parent == (wmproto.NodeID{}) || e.Child == e.Parent ||
		!freshPathEvidence(now, maxAge, e.ChildReportAt) ||
		!freshPathEvidence(now, maxAge, e.ParentReportAt) ||
		!freshPathEvidence(now, maxAge, e.ParentAPAt) ||
		!freshPathEvidence(now, maxAge, e.CandidateReportAt) ||
		e.Candidate.AgeMS > pathtelemetry.MaxAgeMS {
		return PathEdge{}, false
	}
	observed := e.CandidateReportAt.Add(-time.Duration(e.Candidate.AgeMS) * time.Millisecond)
	if !freshPathEvidence(now, maxAge, observed) {
		return PathEdge{}, false
	}
	a, c := e.ParentAP, e.Candidate
	if !eligiblePathMAC(a.BSSID) || a.BSSID != c.BSSID ||
		a.FrequencyMHz != c.FrequencyMHz || pathBand(a.FrequencyMHz) == 0 ||
		a.SSID == "" || len(a.SSID) > pathtelemetry.MaxSSID || a.SSID != c.SSID ||
		c.SignalDBm >= 0 || c.SignalDBm < -127 ||
		!knownMatchingPathSecurity(a.Security, c.Security) {
		return PathEdge{}, false
	}
	if !uniqueBackhaulRadio(e.ChildRadios, c.Radio, pathBand(c.FrequencyMHz)) ||
		!uniqueBackhaulRadio(e.ParentRadios, a.Radio, pathBand(a.FrequencyMHz)) {
		return PathEdge{}, false
	}
	oldest := e.ChildReportAt
	for _, at := range []time.Time{e.ParentReportAt, e.ParentAPAt, observed} {
		if at.Before(oldest) {
			oldest = at
		}
	}
	return PathEdge{From: e.Child, To: e.Parent, Cost: 1, SeenAt: oldest, Verified: true}, true
}

func freshPathEvidence(now time.Time, maxAge time.Duration, at time.Time) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= maxAge
}

func eligiblePathMAC(mac [6]byte) bool {
	return mac != ([6]byte{}) && mac[0]&1 == 0
}

func pathBand(freq uint16) uint8 {
	switch {
	case freq >= 2400 && freq < 2500:
		return Band24
	case freq >= 5000 && freq < 5925:
		return Band5
	case freq >= 5925 && freq <= 7125:
		return Band6
	default:
		return 0
	}
}

func knownMatchingPathSecurity(a, c pathtelemetry.Security) bool {
	const knownAKM = pathtelemetry.AKMSAE | pathtelemetry.AKMPSK | pathtelemetry.AKMOWE | pathtelemetry.AKMEAP
	return a.AKMKnown && c.AKMKnown && a.PMFKnown && c.PMFKnown &&
		a.AKM != 0 && a.AKM&^knownAKM == 0 && a.AKM == c.AKM &&
		a.PMF <= 2 && a.PMF == c.PMF
}

func uniqueBackhaulRadio(radios []wmproto.RadioRecord, index, band uint8) bool {
	count := 0
	for _, r := range radios {
		if r.Index != index {
			continue
		}
		count++
		if r.Band != band || r.Channel == 0 || r.Width == 0 ||
			r.Flags&wmproto.RadioBackhaul == 0 {
			return false
		}
	}
	return count == 1
}
