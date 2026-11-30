package coord

import (
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func candidatePathFixture(freq uint16, band uint8, width uint16, radios int) (time.Time, CandidatePathEvidence) {
	now := time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)
	sec := pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true, PMF: 2, PMFKnown: true}
	bssid := [6]byte{2, 1, 2, 3, 4, 5}
	child := []wmproto.RadioRecord{{Index: 7, Band: band, Channel: 37, Width: width, Flags: wmproto.RadioBackhaul}}
	parent := []wmproto.RadioRecord{{Index: 2, Band: band, Channel: 37, Width: width, Flags: wmproto.RadioBackhaul}}
	for i := 1; i < radios; i++ {
		child = append(child, wmproto.RadioRecord{Index: uint8(7 + i), Band: Band24, Channel: 1, Width: 20})
		parent = append(parent, wmproto.RadioRecord{Index: uint8(2 + i), Band: Band24, Channel: 1, Width: 20})
	}
	e := CandidatePathEvidence{Child: wmproto.NodeID{4}, Parent: wmproto.NodeID{2},
		ChildRadios: child, ParentRadios: parent,
		ChildReportAt: now.Add(-time.Second), ParentReportAt: now.Add(-time.Second),
		ParentAP:   pathtelemetry.APBSS{Radio: 2, BSSID: bssid, FrequencyMHz: freq, SSID: "mesh", Security: sec},
		ParentAPAt: now.Add(-2 * time.Second),
		Candidate: pathtelemetry.Candidate{Radio: 7, BSSID: bssid, FrequencyMHz: freq,
			SignalDBm: -50, AgeMS: 500, SSID: "mesh", Security: sec},
		CandidateReportAt: now.Add(-time.Second), Verified: true}
	return now, e
}

func TestEligibleCandidatePathUsesReportedRolesWithoutGenerationAssumptions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		freq   uint16
		band   uint8
		width  uint16
		radios int
		mlo    bool
	}{
		{"single radio 5 GHz 80 MHz", 5180, Band5, 80, 1, false},
		{"multi radio 6 GHz 320 MHz MLO", 6595, Band6, 320, 3, true},
		{"multi radio 6 GHz 160 MHz no MLO", 6595, Band6, 160, 3, false},
		{"single radio 2.4 GHz 20 MHz", 2437, Band24, 20, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now, e := candidatePathFixture(tc.freq, tc.band, tc.width, tc.radios)
			if tc.mlo {
				e.ChildRadios[0].Flags |= wmproto.RadioMLO
				e.ParentRadios[0].Flags |= wmproto.RadioMLO
			}
			edge, ok := EligibleCandidatePath(now, 3*time.Second, e)
			if !ok || !edge.Verified || edge.From != e.Child || edge.To != e.Parent || edge.Cost != 1 ||
				!edge.SeenAt.Equal(e.ParentAPAt) {
				t.Fatalf("unexpected edge: %+v %v", edge, ok)
			}
		})
	}
}

func TestEligibleCandidatePathFailsClosedOnMissingStaleOrMismatchedEvidence(t *testing.T) {
	now, base := candidatePathFixture(6595, Band6, 320, 2)
	tests := map[string]func(*CandidatePathEvidence){
		"unverified sources":    func(e *CandidatePathEvidence) { e.Verified = false },
		"missing AP identity":   func(e *CandidatePathEvidence) { e.ParentAP.BSSID = [6]byte{} },
		"BSSID mismatch":        func(e *CandidatePathEvidence) { e.Candidate.BSSID[5]++ },
		"SSID mismatch":         func(e *CandidatePathEvidence) { e.Candidate.SSID = "other" },
		"frequency mismatch":    func(e *CandidatePathEvidence) { e.Candidate.FrequencyMHz = 6500 },
		"unknown AP AKM":        func(e *CandidatePathEvidence) { e.ParentAP.Security.AKMKnown = false },
		"unknown candidate PMF": func(e *CandidatePathEvidence) { e.Candidate.Security.PMFKnown = false },
		"AKM mismatch":          func(e *CandidatePathEvidence) { e.Candidate.Security.AKM = pathtelemetry.AKMPSK },
		"PMF mismatch":          func(e *CandidatePathEvidence) { e.Candidate.Security.PMF = 1 },
		"stale AP":              func(e *CandidatePathEvidence) { e.ParentAPAt = now.Add(-4 * time.Second) },
		"stale candidate cache": func(e *CandidatePathEvidence) { e.Candidate.AgeMS = 2500 },
		"missing parent radio":  func(e *CandidatePathEvidence) { e.ParentRadios = nil },
		"wrong child band":      func(e *CandidatePathEvidence) { e.ChildRadios[0].Band = Band5 },
		"missing role":          func(e *CandidatePathEvidence) { e.ChildRadios[0].Flags = 0 },
		"unknown width":         func(e *CandidatePathEvidence) { e.ParentRadios[0].Width = 0 },
		"duplicate radio index": func(e *CandidatePathEvidence) { e.ChildRadios = append(e.ChildRadios, e.ChildRadios[0]) },
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			e := base
			e.ChildRadios = append([]wmproto.RadioRecord(nil), base.ChildRadios...)
			e.ParentRadios = append([]wmproto.RadioRecord(nil), base.ParentRadios...)
			edit(&e)
			if edge, ok := EligibleCandidatePath(now, 3*time.Second, e); ok {
				t.Fatalf("unsafe edge: %+v", edge)
			}
		})
	}
}
