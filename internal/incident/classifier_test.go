package incident

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

func baseline(now time.Time) []Sample {
	s := make([]Sample, 3)
	for i := range s {
		s[i] = Sample{ObservedAt: now.Add(time.Duration(i-2) * time.Second), Node: wmproto.NodeID{1}, Boot: wmproto.BootID{2},
			GPS: GPSObservation{Expected: true, Reported: true, FixValid: true, HDOPTenths: 15},
			RF: RFObservation{Radio: [6]byte{2, 1, 2, 3, 4, 5}, Peer: [6]byte{2, 1, 2, 3, 4, 6},
				Associated: true, HaveAssociation: true, BusyPct: 75, HaveBusy: true, NoiseDBm: -92, HaveNoise: true,
				RSSIDBm: -48, HaveRSSI: true, RetryPermil: 20, HaveRetry: true,
				PMFRequired: true, HavePMFPolicy: true, HaveUnprotectedDeauth: true}}
	}
	return s
}

func TestNormalAndGPSLossDoNotChangeRFClassification(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	s := baseline(now)
	got := Classify(now, s)
	if got.State != Normal || !got.EvidenceComplete || got.CauseKnown || got.RFPresence != RFHaveAssociation|RFHaveBusy|RFHaveNoise|RFHaveRSSI|RFHaveRetry|RFHavePMFPolicy|RFHaveUnprotectedDeauth {
		t.Fatalf("normal status: %+v", got)
	}
	for i := range s {
		s[i].GPS.Reported = false
		s[i].GPS.FixValid = false
	}
	got = Classify(now, s)
	if got.State != GPSUnavailable || got.RF != Normal || got.Association != Normal || got.SuspicionLevel != 0 {
		t.Fatalf("GPS loss became RF or attack: %+v", got)
	}
	for i := range s {
		s[i].GPS.Reported = true
		s[i].GPS.FixValid = true
		s[i].GPS.HDOPTenths = 0
	}
	if got = Classify(now, s); got.GPS != Unknown || got.State != Unknown {
		t.Fatalf("unknown HDOP treated as good: %+v", got)
	}
	for i := range s {
		s[i].GPS.FixValid = false
	}
	if got = Classify(now, s); got.State != GPSDegraded {
		t.Fatalf("no fix missed: %+v", got)
	}
}

func TestSustainedRFSuspicionRequiresCorroboration(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	s := baseline(now)
	for i := range s {
		s[i].RF.BusyPct = 235
		s[i].RF.NoiseDBm = -70
		s[i].RF.RSSIDBm = -62
		s[i].RF.RetryPermil = 200
	}
	got := Classify(now, s)
	if got.State != RFAnomalySuspected || got.SuspicionLevel != 1 || got.CauseKnown {
		t.Fatalf("RF suspicion: %+v", got)
	}
	s[1].RF.HaveNoise = false
	if got = Classify(now, s); got.State == RFAnomalySuspected || got.EvidenceComplete {
		t.Fatalf("missing survey was attack evidence: %+v", got)
	}
	s[1].RF.HaveNoise = true
	s[1].RF.NoiseDBm = -92
	if got = Classify(now, s); got.State == RFAnomalySuspected {
		t.Fatalf("single noisy spike accepted: %+v", got)
	}
	s[1].RF.NoiseDBm = -70
	s[1].RF.BusyPct = 80
	if got = Classify(now, s); got.State == RFAnomalySuspected {
		t.Fatalf("missing busy corroboration accepted: %+v", got)
	}
}

func TestCongestionDistinctFromNoisyRFSuspicion(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	s := baseline(now)
	for i := range s {
		s[i].RF.BusyPct = 235
		s[i].RF.RetryPermil = 180
	}
	got := Classify(now, s)
	if got.State != CongestionObserved || got.RF != CongestionObserved || got.SuspicionLevel != 0 || got.CauseKnown {
		t.Fatalf("congestion mislabeled: %+v", got)
	}
	for i := range s {
		s[i].RF.HaveBusy = false
	}
	if got = Classify(now, s); got.RF != Unknown {
		t.Fatalf("missing busy counter interpreted as congestion: %+v", got)
	}
}

func TestManagementSuspicionNeedsPMFAndMonotonicEvents(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	s := baseline(now)
	for i := range s {
		s[i].RF.UnprotectedDeauth = uint32(i * 4)
	}
	got := Classify(now, s)
	if got.State != ManagementAttackSuspected || got.SuspicionLevel != 2 || got.CauseKnown {
		t.Fatalf("PMF anomaly: %+v", got)
	}
	s[1].RF.UnprotectedDeauth = 0
	if got = Classify(now, s); got.Association == ManagementAttackSuspected {
		t.Fatalf("single burst accepted: %+v", got)
	}
	s[1].RF.UnprotectedDeauth = 4
	s[2].RF.UnprotectedDeauth = 3
	if got = Classify(now, s); got.Association != Unknown {
		t.Fatalf("counter reset accepted: %+v", got)
	}
	s[2].RF.UnprotectedDeauth = 8
	s[1].RF.HaveUnprotectedDeauth = false
	if got = Classify(now, s); got.Association != Unknown {
		t.Fatalf("missing event counter accepted: %+v", got)
	}
	s[1].RF.HaveUnprotectedDeauth = true
	s[1].RF.PlannedRoam = true
	if got = Classify(now, s); got.Association != Unknown {
		t.Fatalf("planned roam accepted as attack: %+v", got)
	}
}

func TestStaleDuplicateOrCrossBootWindowsFailClosed(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	s := baseline(now)
	for i := range s {
		s[i].RF.BusyPct = 235
		s[i].RF.NoiseDBm = -70
		s[i].RF.RSSIDBm = -62
		s[i].RF.RetryPermil = 200
	}
	for name, edit := range map[string]func([]Sample){
		"missing boot":        func(x []Sample) { x[2].Boot = wmproto.BootID{} },
		"duplicate timestamp": func(x []Sample) { x[1].ObservedAt = x[0].ObservedAt },
		"cross boot":          func(x []Sample) { x[1].Boot = wmproto.BootID{3} },
		"cross peer":          func(x []Sample) { x[1].RF.Peer = [6]byte{2, 9} },
		"stale": func(x []Sample) {
			for i := range x {
				x[i].ObservedAt = x[i].ObservedAt.Add(-11 * time.Second)
			}
		},
		"gap": func(x []Sample) { x[1].ObservedAt = now.Add(-7 * time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			x := append([]Sample(nil), s...)
			edit(x)
			got := Classify(now, x)
			if got.State == RFAnomalySuspected || got.Association == ManagementAttackSuspected {
				t.Fatalf("invalid window admitted: %+v", got)
			}
		})
	}
}

func TestWireAdapterDoesNotInventCounterPresence(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	var s []Sample
	for i := 0; i < 3; i++ {
		s = append(s, FromAuthenticatedReport(now.Add(time.Duration(i-2)*time.Second), wmproto.NodeID{1}, wmproto.BootID{2},
			true, true, wmproto.PositionRecord{Flags: wmproto.PositionValid, HDOP: 12},
			wmproto.RadioRecord{MAC: [6]byte{2, 1, 2, 3, 4, 5}, NoiseDBm: -70, BusyPct: 250},
			wmproto.LinkRecord{Peer: [6]byte{2, 1, 2, 3, 4, 6}, RSSI: -62, RetryPermil: 255,
				Flags: wmproto.LinkBackhaul | wmproto.LinkBidirectional}))
	}
	got := Classify(now, s)
	if got.RF != Unknown || got.Association != Unknown || got.SuspicionLevel != 0 ||
		got.RFPresence != RFHaveNoise|RFHaveRSSI {
		t.Fatalf("wire ambiguity manufactured incident: %+v", got)
	}
}
