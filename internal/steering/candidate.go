package steering

import (
	"bytes"
	"time"
)

// BSSObservation is a candidate AP whose identity, security and reachability
// have been verified by the caller. A radio MAC or shared network ID alone is
// insufficient to establish SSID/security compatibility.
type BSSObservation struct {
	Target    Target
	SSID      string
	AKM       string
	SeenAt    time.Time
	Score     int32
	Reachable bool
}

// CandidatePolicy describes the station's current BSS and the minimum
// improvement required before asking it to roam. The caller must provide a
// score derived from the same metric as the candidate scores.
type CandidatePolicy struct {
	CurrentBSSID [6]byte
	SSID         string
	AKM          string
	CurrentScore int32
	HaveScore    bool
	MinGain      int32
	MaxAge       time.Duration
}

// BestCandidate chooses the highest-scoring fresh and compatible BSS. Ties
// break by BSSID, independent of report order. It fails closed if essential
// identity, security, age or hysteresis inputs are absent.
func BestCandidate(now time.Time, policy CandidatePolicy, observations []BSSObservation) (Target, bool) {
	if now.IsZero() || policy.CurrentBSSID == ([6]byte{}) || policy.CurrentBSSID[0]&1 != 0 ||
		policy.SSID == "" || policy.AKM == "" || !policy.HaveScore ||
		policy.MaxAge <= 0 || policy.MinGain <= 0 {
		return Target{}, false
	}
	var best BSSObservation
	found := false
	for _, o := range observations {
		mac := o.Target.BSSID
		if mac == ([6]byte{}) || mac[0]&1 != 0 || mac == policy.CurrentBSSID ||
			o.Target.OperClass == 0 || o.Target.Channel == 0 || o.Target.PhyType == 0 ||
			!o.Reachable || o.SSID != policy.SSID || o.AKM != policy.AKM || o.SeenAt.IsZero() ||
			o.SeenAt.After(now) || now.Sub(o.SeenAt) > policy.MaxAge ||
			int64(o.Score)-int64(policy.CurrentScore) < int64(policy.MinGain) {
			continue
		}
		if !found || o.Score > best.Score || (o.Score == best.Score && bytes.Compare(mac[:], best.Target.BSSID[:]) < 0) {
			best, found = o, true
		}
	}
	if !found {
		return Target{}, false
	}
	return best.Target, true
}

// PlanTargetedRequest asks a station to consider a verified candidate. It
// fails closed without one and never forces disassociation; the client may
// reject or ignore the suggestion.
func PlanTargetedRequest(now time.Time, staMAC [6]byte, policy CandidatePolicy, observations []BSSObservation) (Request, bool) {
	if staMAC == ([6]byte{}) || staMAC[0]&1 != 0 {
		return Request{}, false
	}
	candidate, ok := BestCandidate(now, policy, observations)
	if !ok {
		return Request{}, false
	}
	return Request{StaMAC: staMAC, Targets: []Target{candidate}, Preferred: true}, true
}
