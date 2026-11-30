package main

import (
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/wmproto"
)

type fakePathCandidates struct {
	reads int
	list  []backhaul.Candidate
}

func (f *fakePathCandidates) CachedCandidates(_ string, _ time.Duration) ([]backhaul.Candidate, error) {
	f.reads++
	return f.list, nil
}

func TestPathTelemetryCacheThrottleFreshnessAndUnknownSecurity(t *testing.T) {
	now := time.Now()
	reads := 0
	ap := hostapd.APIdentity{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, SSID: "wmesh-bh", AKM: "SAE", FrequencyMHz: 6595, ObservedAt: now}
	station := &fakePathCandidates{list: []backhaul.Candidate{{BSSID: [6]byte{2, 1, 2, 3, 4, 6}, SSID: "wmesh-bh", FrequencyMHz: 6595,
		SignalDBm: -53, AKMAdvertised: "SAE", ObservedAt: now.Add(-2 * time.Second)}}}
	cache := newPathTelemetryCache([]pathAPSource{{radio: 2, read: func(_ time.Duration) (hostapd.APIdentity, error) {
		reads++
		return ap, nil
	}}}, []pathCandidateSource{{radio: 2, ssid: "wmesh-bh", reader: station}})
	cache.Refresh(now)
	cache.Refresh(now.Add(time.Second))
	if reads != 1 || station.reads != 1 {
		t.Fatalf("unbounded refresh: ap=%d candidates=%d", reads, station.reads)
	}
	extras, fresh := cache.Snapshot(now.Add(3 * time.Second))
	if !fresh || extras.NumAPBSS != 1 || extras.NumCandidates != 1 || extras.APBSS[0].Security.PMFKnown || extras.Candidates[0].Security.PMFKnown || extras.Candidates[0].AgeMS < 4000 {
		t.Fatalf("snapshot lost unknown PMF or age: %+v fresh=%v", extras, fresh)
	}
	encoded, err := pathtelemetry.Append(nil, extras)
	if err != nil || len(encoded) == 0 || len(encoded) > pathtelemetry.MaxBytes {
		t.Fatalf("snapshot not encodable: len=%d err=%v", len(encoded), err)
	}
	if stale, ok := cache.Snapshot(now.Add(31 * time.Second)); ok || stale.NumAPBSS != 0 || stale.NumCandidates != 0 {
		t.Fatalf("stale snapshot survived: %+v", stale)
	}
}

func TestPathTelemetryCachePublishesOnlyFreshOwnedParentStations(t *testing.T) {
	now := time.Now()
	bssid, sta := [6]byte{2, 1, 2, 3, 4, 5}, [6]byte{2, 6, 7, 8, 9, 10}
	ap := hostapd.APIdentity{BSSID: bssid, SSID: "wmesh-bh", AKM: "SAE", FrequencyMHz: 6595, ObservedAt: now}
	source := pathAPSource{radio: 2,
		read: func(time.Duration) (hostapd.APIdentity, error) { return ap, nil },
		stations: func(got [6]byte, _ time.Duration) ([][6]byte, error) {
			if got != bssid {
				t.Fatal("wrong AP identity handed to station reader")
			}
			return [][6]byte{sta}, nil
		}}
	cache := newPathTelemetryCache([]pathAPSource{source}, nil)
	cache.Refresh(now)
	e, ok := cache.Snapshot(time.Now().Add(time.Second))
	if !ok || e.NumParentStations != 1 || e.ParentStations[0].BSSID != bssid ||
		e.ParentStations[0].StationMAC != sta || e.ParentStations[0].AgeMS > 2000 {
		t.Fatalf("owned station missing: %+v", e)
	}
	e, _ = cache.Snapshot(time.Now().Add(4 * time.Second))
	if e.NumParentStations != 0 {
		t.Fatal("stale station survived")
	}
}

func TestParentProofRequiresFreshReadAfterExactQueuedChallenge(t *testing.T) {
	now := time.Now()
	bssid, sta := [6]byte{2, 1, 2, 3, 4, 5}, [6]byte{2, 6, 7, 8, 9, 10}
	ap := hostapd.APIdentity{BSSID: bssid, SSID: "wmesh-bh", AKM: "SAE", FrequencyMHz: 6595, ObservedAt: now}
	stationReads, fail := 0, false
	cache := newPathTelemetryCache([]pathAPSource{{radio: 2,
		read: func(time.Duration) (hostapd.APIdentity, error) { return ap, nil },
		stations: func(_ [6]byte, _ time.Duration) ([][6]byte, error) {
			stationReads++
			if fail {
				return nil, errors.New("hostapd unavailable")
			}
			return [][6]byte{sta}, nil
		}}}, nil)
	cache.expectedSSID = "wmesh-bh"
	cache.Refresh(now) // a periodic sighting before the challenge
	before := stationReads
	challenge := [16]byte{1}
	if !cache.QueueParentProof(challenge, bssid, sta) {
		t.Fatal("exact proof request rejected")
	}
	if e, _ := cache.Snapshot(time.Now()); e.ParentProof.Present {
		t.Fatal("pre-challenge cached sighting reused as proof")
	}
	if cache.QueueParentProof([16]byte{2}, bssid, sta) {
		t.Fatal("full queue admitted another proof request")
	}
	req := <-cache.proofRequest
	cache.refreshParentProof(req)
	e, _ := cache.Snapshot(time.Now())
	if stationReads <= before || !e.ParentProof.Present || e.ParentProof.Challenge != challenge ||
		e.ParentProof.BSSID != bssid || e.ParentProof.StationMAC != sta {
		t.Fatalf("fresh read was not bound to challenge: %+v reads=%d", e.ParentProof, stationReads)
	}
	fail = true
	if !cache.QueueParentProof([16]byte{3}, bssid, sta) {
		t.Fatal("next proof request rejected")
	}
	cache.refreshParentProof(<-cache.proofRequest)
	if e, _ := cache.Snapshot(time.Now()); e.ParentProof.Present {
		t.Fatal("failed fresh read retained old proof")
	}
}

func TestPathTelemetryCacheCapsSourcesAndDropsFailedRefresh(t *testing.T) {
	now := time.Now()
	reads := 0
	var sources []pathAPSource
	for i := 0; i < pathtelemetry.MaxAPBSS+3; i++ {
		j := i
		sources = append(sources, pathAPSource{radio: uint8(i), read: func(_ time.Duration) (hostapd.APIdentity, error) {
			reads++
			if reads > pathtelemetry.MaxAPBSS {
				return hostapd.APIdentity{}, errors.New("socket unavailable")
			}
			return hostapd.APIdentity{BSSID: [6]byte{2, 1, 2, 3, 4, byte(j + 1)}, SSID: "mesh", AKM: "SAE", FrequencyMHz: 5180, ObservedAt: now}, nil
		}})
	}
	cache := newPathTelemetryCache(sources, nil)
	cache.Refresh(now)
	if reads != pathtelemetry.MaxAPBSS {
		t.Fatalf("read %d sources, cap=%d", reads, pathtelemetry.MaxAPBSS)
	}
	if e, ok := cache.Snapshot(now); !ok || e.NumAPBSS != pathtelemetry.MaxAPBSS {
		t.Fatalf("initial snapshot %+v, %v", e, ok)
	}
	cache.Refresh(now.Add(11 * time.Second))
	if e, ok := cache.Snapshot(now.Add(11 * time.Second)); ok || e.NumAPBSS != 0 {
		t.Fatalf("old AP identity survived failed freshness check: %+v", e)
	}
}

func TestPathTelemetryCacheFindsMeshAPAfterUnrelatedHostapdSockets(t *testing.T) {
	now := time.Now()
	var sources []pathAPSource
	for i := 0; i < 5; i++ {
		j := i
		sources = append(sources, pathAPSource{radio: uint8(i), read: func(_ time.Duration) (hostapd.APIdentity, error) {
			ssid := "vendor-ap"
			if j == 4 {
				ssid = "configured-mesh"
			}
			return hostapd.APIdentity{BSSID: [6]byte{2, 1, 2, 3, 4, byte(j + 1)}, SSID: ssid,
				AKM: "SAE", FrequencyMHz: 5180, ObservedAt: now}, nil
		}})
	}
	cache := newPathTelemetryCache(sources, nil)
	cache.expectedSSID = "configured-mesh"
	cache.Refresh(now)
	extras, ok := cache.Snapshot(now)
	if !ok || extras.NumAPBSS != 1 || extras.APBSS[0].SSID != "configured-mesh" {
		t.Fatalf("mesh AP hidden by unrelated sockets: %+v, %v", extras, ok)
	}
}

func TestTrialScanPrecedesOlderAdvisoryCacheAndKeepsItsOriginalAge(t *testing.T) {
	now := time.Now()
	target := backhaul.Candidate{SSID: "mesh", BSSID: [6]byte{2, 1}, FrequencyMHz: 5180, SignalDBm: -46,
		ObservedAt: now.Add(-time.Second), AKMAdvertised: "SAE", PMFKnown: true, PMF: 2}
	cache := newPathTelemetryCache(nil, nil)
	cache.readyCandidate = cachedCandidate{3, target}
	stale := target
	stale.ObservedAt = now.Add(-8 * time.Second)
	cache.cachedCandidate[0] = cachedCandidate{3, stale}
	other := target
	other.BSSID[1]++
	cache.cachedCandidate[1] = cachedCandidate{3, other}
	cache.numCachedCandidate = 2
	got, _ := cache.Snapshot(now)
	if got.NumCandidates != 2 || got.Candidates[0].BSSID != target.BSSID || got.Candidates[0].AgeMS != 1000 {
		t.Fatalf("lost or duplicated ready candidate: %+v", got.Candidates)
	}
	got, _ = cache.Snapshot(now.Add(3 * time.Second))
	if got.NumCandidates != 2 || got.Candidates[0].AgeMS != 11000 {
		t.Fatalf("expired readiness refreshed old scan: %+v", got.Candidates)
	}
}

func TestRelayRadioSourceRequiresFreshOwnedMeshAP(t *testing.T) {
	now := time.Now()
	cache := newPathTelemetryCache(nil, nil)
	base := radio.NewSource(radio.Capabilities{Radios: []radio.Radio{{Index: 2}, {Index: 3}}})
	source := relayRadioSource{base, cache}
	var dst [wmproto.MaxRadios]wmproto.RadioRecord
	cache.numCachedAP = 1
	cache.cachedAP[0] = cachedAP{radio: 2, identity: hostapd.APIdentity{ObservedAt: now}}
	for _, tc := range []struct {
		owned bool
		age   time.Duration
		want  bool
	}{
		{false, 0, false}, {true, time.Second, true}, {true, -time.Second, false}, {true, pathTelemetryMaxAge + 1, false},
	} {
		cache.cachedAP[0].owned = tc.owned
		if n := source.Radios(dst[:], now.Add(tc.age)); n != 2 ||
			(dst[0].Flags&wmproto.RadioBackhaul != 0) != tc.want || dst[1].Flags&wmproto.RadioBackhaul != 0 {
			t.Fatalf("owned %v, age %s: records %+v", tc.owned, tc.age, dst[:n])
		}
	}
}
