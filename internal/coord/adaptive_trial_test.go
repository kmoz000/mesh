package coord

import (
	"testing"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestDegradedTrialCapabilitySimulation(t *testing.T) {
	for _, generation := range []int{6, 7} {
		for _, width := range []int{20, 40, 80, 160, 320} {
			for _, radios := range []int{1, 2} {
				for _, mlo := range []bool{false, true} {
					freq, band := uint16(5180), uint8(Band5)
					if generation == 7 {
						freq, band = 6595, Band6
					}
					now, evidence := candidatePathFixture(freq, band, uint16(width), radios)
					if mlo {
						evidence.ChildRadios[0].Flags |= wmproto.RadioMLO
						evidence.ParentRadios[0].Flags |= wmproto.RadioMLO
					}
					if _, ok := EligibleCandidatePath(now, 3*time.Second, evidence); !ok {
						t.Fatalf("exact candidate rejected: gen=%d width=%d radios=%d mlo=%v", generation, width, radios, mlo)
					}
					current := wmproto.LinkRecord{RSSI: -69, NoiseDBm: -91,
						RetryPermil: 180, AgeMs: 100, Confidence: 230,
						Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
					candidate := pathtelemetry.Candidate{SignalDBm: -62, AgeMS: 100}
					if !AdmitDegradedTrial(now, now.Add(-time.Second), 3*time.Second, current, candidate) {
						t.Fatalf("valid degraded trial denied: gen=%d width=%d radios=%d mlo=%v", generation, width, radios, mlo)
					}
					current.RetryPermil = 5
					if AdmitDegradedTrial(now, now.Add(-time.Second), 3*time.Second, current, candidate) {
						t.Fatalf("healthy path explored: gen=%d width=%d radios=%d mlo=%v", generation, width, radios, mlo)
					}
				}
			}
		}
	}
}

func TestDegradedTrialRejectsStaleAndWeakCandidate(t *testing.T) {
	now := time.Unix(1000, 0)
	current := wmproto.LinkRecord{RSSI: -80, NoiseDBm: -90,
		AgeMs: 100, Confidence: 230, Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}
	candidate := pathtelemetry.Candidate{SignalDBm: -60, AgeMS: 100}
	if !AdmitDegradedTrial(now, now, 3*time.Second, current, candidate) {
		t.Fatal("fresh degraded path denied")
	}
	for _, change := range []func(*wmproto.LinkRecord, *pathtelemetry.Candidate){
		func(l *wmproto.LinkRecord, _ *pathtelemetry.Candidate) { l.AgeMs = 3001 },
		func(_ *wmproto.LinkRecord, c *pathtelemetry.Candidate) { c.AgeMS = 3001 },
		func(_ *wmproto.LinkRecord, c *pathtelemetry.Candidate) { c.SignalDBm = -85 },
		func(l *wmproto.LinkRecord, _ *pathtelemetry.Candidate) { l.Confidence = 100 },
	} {
		l, c := current, candidate
		change(&l, &c)
		if AdmitDegradedTrial(now, now, 3*time.Second, l, c) {
			t.Fatal("unqualified evidence admitted")
		}
	}
}
