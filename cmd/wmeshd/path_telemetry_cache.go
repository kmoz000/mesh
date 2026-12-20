package main

import (
	"sync"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/wmproto"
)

const (
	pathTelemetryRefreshInterval = 10 * time.Second
	pathTelemetryMaxAge          = 30 * time.Second
	pathTelemetryReadTimeout     = 500 * time.Millisecond
	pathTelemetryMaxAPSources    = 16 // inspect hostapd sockets, publish at most MaxAPBSS mesh APs
)

// pathAPSource must refer only to a locally owned hostapd AP socket. The
// read function is ReadIdentity; it never receives a credential or a command.
type pathAPSource struct {
	radio    uint8
	read     func(time.Duration) (hostapd.APIdentity, error)
	stations func([6]byte, time.Duration) ([][6]byte, error)
}

type pathCandidateReader interface {
	CachedCandidates(string, time.Duration) ([]backhaul.Candidate, error)
}

type pathCandidateSource struct {
	radio  uint8
	ssid   string
	reader pathCandidateReader
}

type cachedAP struct {
	radio    uint8
	identity hostapd.APIdentity
	owned    bool
}

type cachedCandidate struct {
	radio     uint8
	candidate backhaul.Candidate
}

type cachedParentStation struct {
	proof      pathtelemetry.ParentStation
	observedAt time.Time
}

type parentProofRequest struct {
	challenge [16]byte
	bssid     [6]byte
	station   [6]byte
}

type cachedParentProof struct {
	proof      pathtelemetry.ParentProof
	observedAt time.Time
}

// pathTelemetryCache is a read-only, bounded snapshot source for v3 Reports.
// Refresh is called by the daemon's existing periodic loop; it starts no scan
// and changes no association. An unsuccessful refresh drops the old snapshot.
type pathTelemetryCache struct {
	mu                      sync.Mutex
	aps                     [pathTelemetryMaxAPSources]pathAPSource
	numAP                   int
	expectedSSID            string // runtime mesh SSID; omit unrelated local APs
	stations                [pathtelemetry.MaxCandidates]pathCandidateSource
	numStation              int
	lastTry                 time.Time
	refreshing              bool
	cachedAP                [pathtelemetry.MaxAPBSS]cachedAP
	numCachedAP             int
	readyCandidate          cachedCandidate // last independently read BSS advertised for a guarded trial
	cachedCandidate         [pathtelemetry.MaxCandidates]cachedCandidate
	numCachedCandidate      int
	cachedParentStations    [pathtelemetry.MaxParentStations]cachedParentStation
	numCachedParentStations int
	proofRequest            chan parentProofRequest
	parentProof             cachedParentProof
}

func newPathTelemetryCache(aps []pathAPSource, stations []pathCandidateSource) *pathTelemetryCache {
	c := &pathTelemetryCache{proofRequest: make(chan parentProofRequest, 1)}
	c.numAP = min(len(aps), len(c.aps))
	copy(c.aps[:], aps[:c.numAP])
	c.numStation = min(len(stations), len(c.stations))
	copy(c.stations[:], stations[:c.numStation])
	return c
}

// QueueParentProof never performs socket I/O. A full queue refuses a second
// request; the controller must retry with a new exchange rather than reuse a
// prior read. The old proof is cleared as soon as a new request is admitted.
func (c *pathTelemetryCache) QueueParentProof(challenge [16]byte, bssid, station [6]byte) bool {
	if c == nil || c.proofRequest == nil || challenge == ([16]byte{}) ||
		bssid == ([6]byte{}) || bssid[0]&1 != 0 || station == ([6]byte{}) ||
		station[0]&1 != 0 || bssid == station {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case c.proofRequest <- parentProofRequest{challenge, bssid, station}:
		c.parentProof = cachedParentProof{}
		return true
	default:
		return false
	}
}

// refreshParentProof must run in the dedicated socket worker. It starts an
// exact owned-AP identity and station read only after the Query request was
// received. A failed read never reuses the periodic station cache.
func (c *pathTelemetryCache) refreshParentProof(req parentProofRequest) {
	c.mu.Lock()
	aps, nAP, expectedSSID := c.aps, c.numAP, c.expectedSSID
	c.parentProof = cachedParentProof{}
	c.mu.Unlock()
	for i := 0; i < nAP; i++ {
		s := aps[i]
		if s.read == nil || s.stations == nil {
			continue
		}
		a, err := s.read(pathTelemetryReadTimeout)
		if err != nil || a.BSSID != req.bssid || expectedSSID == "" || a.SSID != expectedSSID {
			continue
		}
		if _, ok := pathtelemetry.APFromReadback(a, s.radio, time.Now(), pathTelemetryMaxAge); !ok {
			continue
		}
		macs, err := s.stations(a.BSSID, pathTelemetryReadTimeout)
		if err != nil || len(macs) > 16 {
			continue
		}
		for _, mac := range macs {
			if mac == req.station {
				at := time.Now()
				c.mu.Lock()
				c.parentProof = cachedParentProof{proof: pathtelemetry.ParentProof{
					Present: true, Challenge: req.challenge, BSSID: req.bssid,
					StationMAC: req.station}, observedAt: at}
				c.mu.Unlock()
				return
			}
		}
	}
}

// SetAPSources replaces the bounded AP socket set after hostapd discovery.
// Refresh copies it under the lock before doing any socket I/O.
func (c *pathTelemetryCache) SetAPSources(aps []pathAPSource) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.aps = [pathTelemetryMaxAPSources]pathAPSource{}
	c.numAP = min(len(aps), len(c.aps))
	copy(c.aps[:], aps[:c.numAP])
	c.mu.Unlock()
}

// Refresh performs a bounded read if the interval has elapsed. The read
// functions are allowed to fail independently; no raw control reply is logged.
func (c *pathTelemetryCache) Refresh(now time.Time) {
	if c == nil || now.IsZero() {
		return
	}
	c.mu.Lock()
	if c.refreshing || (!c.lastTry.IsZero() && !now.Before(c.lastTry) && now.Sub(c.lastTry) < pathTelemetryRefreshInterval) {
		c.mu.Unlock()
		return
	}
	c.refreshing, c.lastTry = true, now
	aps, stations := c.aps, c.stations
	nAP, nStation := c.numAP, c.numStation
	c.mu.Unlock()

	var observedAP [pathtelemetry.MaxAPBSS]cachedAP
	var observedCandidate [pathtelemetry.MaxCandidates]cachedCandidate
	var observedParentStations [pathtelemetry.MaxParentStations]cachedParentStation
	var nObservedAP, nObservedCandidate int
	var nObservedParentStations int
	for i := 0; i < nAP; i++ {
		if nObservedAP == len(observedAP) {
			break
		}
		s := aps[i]
		if s.read == nil {
			continue
		}
		a, err := s.read(pathTelemetryReadTimeout)
		if err != nil {
			continue
		}
		if c.expectedSSID != "" && a.SSID != c.expectedSSID {
			continue
		}
		readAt := now
		if wall := time.Now(); wall.After(readAt) {
			readAt = wall
		}
		if _, ok := pathtelemetry.APFromReadback(a, s.radio, readAt, pathTelemetryMaxAge); ok {
			duplicate := false
			for j := 0; j < nObservedAP; j++ {
				duplicate = duplicate || observedAP[j].identity.BSSID == a.BSSID
			}
			if duplicate {
				continue
			}
			observedAP[nObservedAP] = cachedAP{radio: s.radio, identity: a}
			nObservedAP++
			if s.stations != nil && nObservedParentStations < len(observedParentStations) {
				macs, err := s.stations(a.BSSID, pathTelemetryReadTimeout)
				if err == nil {
					observedAP[nObservedAP-1].owned = c.expectedSSID != ""
					for _, mac := range macs {
						if nObservedParentStations == len(observedParentStations) {
							break
						}
						observedParentStations[nObservedParentStations] = cachedParentStation{
							proof: pathtelemetry.ParentStation{BSSID: a.BSSID, StationMAC: mac}, observedAt: time.Now()}
						nObservedParentStations++
					}
				}
			}
		}
	}
	for i := 0; i < nStation; i++ {
		s := stations[i]
		if s.reader == nil || s.ssid == "" {
			continue
		}
		candidates, err := s.reader.CachedCandidates(s.ssid, pathTelemetryMaxAge)
		if err != nil {
			continue
		}
		for _, candidate := range candidates {
			if nObservedCandidate == len(observedCandidate) {
				break
			}
			readAt := now
			if wall := time.Now(); wall.After(readAt) {
				readAt = wall
			}
			if _, ok := pathtelemetry.CandidateFromCache(candidate, s.radio, readAt); !ok {
				continue
			}
			duplicate := false
			for j := 0; j < nObservedAP; j++ {
				duplicate = duplicate || observedAP[j].identity.BSSID == candidate.BSSID
			}
			for j := 0; j < nObservedCandidate; j++ {
				duplicate = duplicate || observedCandidate[j].candidate.BSSID == candidate.BSSID
			}
			if duplicate {
				continue
			}
			observedCandidate[nObservedCandidate] = cachedCandidate{s.radio, candidate}
			nObservedCandidate++
		}
	}
	c.mu.Lock()
	c.cachedAP, c.numCachedAP = observedAP, nObservedAP
	c.cachedCandidate, c.numCachedCandidate = observedCandidate, nObservedCandidate
	c.cachedParentStations, c.numCachedParentStations = observedParentStations, nObservedParentStations
	c.refreshing = false
	c.mu.Unlock()
}

// Snapshot returns only observations still fresh at Report generation. Its
// boolean is true when at least one AP or candidate remains fresh.
func (c *pathTelemetryCache) Snapshot(now time.Time) (pathtelemetry.Extras, bool) {
	var out pathtelemetry.Extras
	if c == nil || now.IsZero() {
		return out, false
	}
	c.mu.Lock()
	aps, candidates, ready := c.cachedAP, c.cachedCandidate, c.readyCandidate
	nAP, nCandidate := c.numCachedAP, c.numCachedCandidate
	parentStations, nParentStations := c.cachedParentStations, c.numCachedParentStations
	proof := c.parentProof
	c.mu.Unlock()
	for i := 0; i < nAP; i++ {
		if a, ok := pathtelemetry.APFromReadback(aps[i].identity, aps[i].radio, now, pathTelemetryMaxAge); ok {
			out.APBSS[out.NumAPBSS] = a
			out.NumAPBSS++
		}
	}
	// Put the exact trial BSS first so truncating advisory candidates for
	// the wire budget cannot separate fresh readiness from its scan evidence.
	if candidate, ok := pathtelemetry.CandidateFromCache(ready.candidate, ready.radio, now); ok && candidate.AgeMS <= 3000 {
		local := false
		for _, ap := range out.APBSS[:out.NumAPBSS] {
			local = local || ap.BSSID == candidate.BSSID
		}
		if !local {
			out.Candidates[0] = candidate
			out.NumCandidates++
		}
	}
	for i := 0; i < nCandidate && out.NumCandidates < len(out.Candidates); i++ {
		if c, ok := pathtelemetry.CandidateFromCache(candidates[i].candidate, candidates[i].radio, now); ok {
			if out.NumCandidates > 0 && c.BSSID == out.Candidates[0].BSSID && c.Radio == out.Candidates[0].Radio {
				continue
			}
			out.Candidates[out.NumCandidates] = c
			out.NumCandidates++
		}
	}
	for i := 0; i < nParentStations; i++ {
		p := parentStations[i]
		age := now.Sub(p.observedAt)
		if age < 0 || age > 3*time.Second {
			continue
		}
		owned := false
		for j := 0; j < out.NumAPBSS; j++ {
			owned = owned || out.APBSS[j].BSSID == p.proof.BSSID
		}
		if !owned {
			continue
		}
		p.proof.AgeMS = uint16(age / time.Millisecond)
		out.ParentStations[out.NumParentStations] = p.proof
		out.NumParentStations++
	}
	if proof.proof.Present {
		age := now.Sub(proof.observedAt)
		if age >= 0 && age <= 3*time.Second {
			for i := 0; i < out.NumAPBSS; i++ {
				if out.APBSS[i].BSSID == proof.proof.BSSID {
					proof.proof.AgeMS = uint16(age / time.Millisecond)
					out.ParentProof = proof.proof
					break
				}
			}
		}
	}
	return out, out.NumAPBSS+out.NumCandidates+out.NumParentStations > 0 || out.ParentProof.Present
}

// A relay's downstream AP can occupy a different radio from its uplink STA.
// Mark it in the same radio report used by the planner, but only while an
// independent, ownership-checked hostapd station enumeration remains fresh.
type relayRadioSource struct {
	base  *radio.Source
	cache *pathTelemetryCache
}

func (s relayRadioSource) Radios(dst []wmproto.RadioRecord, now time.Time) int {
	n := s.base.Radios(dst, now)
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	for _, ap := range s.cache.cachedAP[:s.cache.numCachedAP] {
		if !ap.owned || !freshPathEvidenceAt(now, pathTelemetryMaxAge, ap.identity.ObservedAt) {
			continue
		}
		for i := range dst[:n] {
			if dst[i].Index == ap.radio {
				dst[i].Flags |= wmproto.RadioBackhaul
			}
		}
	}
	return n
}
