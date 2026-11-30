// Package incident classifies observed GPS and RF incidents for status only.
// Its output is advisory: no routing, association or radio actuator consumes
// it. In particular, noisy RF counters do not establish malicious jamming.
package incident

import (
	"time"
	"wantasticmesh/internal/wmproto"
)

// State is a status label, not an authorization to change forwarding.
type State string

const (
	Unknown                   State = "unknown"
	Normal                    State = "normal_observed"
	GPSUnavailable            State = "gps_unavailable"
	GPSDegraded               State = "gps_degraded"
	CongestionObserved        State = "channel_congestion_observed"
	RFAnomalySuspected        State = "rf_interference_suspected"
	ManagementAttackSuspected State = "management_frame_attack_suspected"
)

type GPSObservation struct {
	// Expected is configured policy, not inferred from a missing Report.
	Expected   bool
	Reported   bool
	FixValid   bool
	HDOPTenths uint8 // 0 means unknown quality, never a perfect fix
}

type RFObservation struct {
	Radio           [6]byte
	Peer            [6]byte
	Associated      bool
	HaveAssociation bool
	BusyPct         uint8 // 0..255; HaveBusy distinguishes measured idle from missing
	HaveBusy        bool
	NoiseDBm        int8 // 0 is unknown on the wire
	HaveNoise       bool
	RSSIDBm         int8
	HaveRSSI        bool
	RetryPermil     uint16
	HaveRetry       bool
	// Cumulative, independently observed PMF rejection count. Existing
	// Report telemetry does not carry this counter; absent is unknown.
	UnprotectedDeauth     uint32
	HaveUnprotectedDeauth bool
	PMFRequired           bool
	HavePMFPolicy         bool
	PlannedRoam           bool
	RadioReset            bool
}

type Sample struct {
	ObservedAt time.Time
	Node       wmproto.NodeID
	Boot       wmproto.BootID
	GPS        GPSObservation
	RF         RFObservation
}

const (
	RFHaveAssociation uint16 = 1 << iota
	RFHaveBusy
	RFHaveNoise
	RFHaveRSSI
	RFHaveRetry
	RFHavePMFPolicy
	RFHaveUnprotectedDeauth
)

// Status is safe to expose as JSON. CauseKnown is false for every suspected
// attack or interference because these observations cannot attribute cause.
// EvidenceComplete describes the selected State only, not every subsystem.
type Status struct {
	State            State          `json:"state"`
	EvidenceComplete bool           `json:"evidence_complete"`
	CauseKnown       bool           `json:"cause_known"`
	Node             wmproto.NodeID `json:"node"`
	Boot             wmproto.BootID `json:"boot"`
	Radio            [6]byte        `json:"radio"`
	Peer             [6]byte        `json:"peer"`
	GPSReported      bool           `json:"gps_reported"`
	GPSFixValid      bool           `json:"gps_fix_valid"`
	RFPresence       uint16         `json:"rf_presence"`
	SuspicionLevel   uint8          `json:"suspicion_level"` // 0=none/unknown, 1=RF, 2=management frames
	GPS              State          `json:"gps"`
	RF               State          `json:"rf"`
	Association      State          `json:"association"`
	Reason           string         `json:"reason"`
	ObservedAt       time.Time      `json:"observed_at"`
	WindowSamples    int            `json:"window_samples"`
}

// Classify requires at least three ordered samples spanning two seconds for
// sustained RF/association findings. Samples must be recent, from one exact
// radio/peer, and include explicit counter-presence bits. It never treats a
// missing counter or one spike as proof of health or attack.
func Classify(now time.Time, samples []Sample) Status {
	out := Status{State: Unknown, GPS: Unknown, RF: Unknown, Association: Unknown,
		Reason: "insufficient_recent_evidence"}
	if now.IsZero() || len(samples) == 0 {
		return out
	}
	last := samples[len(samples)-1]
	if last.ObservedAt.IsZero() || last.ObservedAt.After(now) || now.Sub(last.ObservedAt) > 3*time.Second ||
		last.Node == (wmproto.NodeID{}) || last.Boot == (wmproto.BootID{}) {
		return out
	}
	out.ObservedAt = last.ObservedAt
	out.WindowSamples = len(samples)
	out.Node, out.Boot, out.Radio, out.Peer = last.Node, last.Boot, last.RF.Radio, last.RF.Peer
	out.GPSReported, out.GPSFixValid = last.GPS.Reported, last.GPS.FixValid
	out.RFPresence = presence(last.RF)
	window := validWindow(now, samples)
	if window {
		out.GPS = gpsState(samples)
		out.RF = rfState(samples)
		out.Association = associationState(samples)
	} else {
		out.GPS = gpsState([]Sample{last})
	}
	switch {
	case out.Association == ManagementAttackSuspected:
		out.State, out.Reason = ManagementAttackSuspected, "sustained_unprotected_management_frames"
		out.SuspicionLevel = 2
	case out.RF == RFAnomalySuspected:
		out.State, out.Reason = RFAnomalySuspected, "sustained_noise_busy_retries_low_snr"
		out.SuspicionLevel = 1
	case out.GPS == GPSUnavailable:
		out.State, out.Reason = GPSUnavailable, "configured_gps_not_reported"
	case out.GPS == GPSDegraded:
		out.State, out.Reason = GPSDegraded, "gps_no_fix_or_poor_dilution"
	case out.RF == CongestionObserved:
		out.State, out.Reason = CongestionObserved, "sustained_busy_channel_with_normal_noise"
	case out.GPS == Normal && out.RF == Normal && out.Association == Normal:
		out.State, out.Reason = Normal, "all_required_observations_normal"
	}
	out.EvidenceComplete = out.State != Unknown
	return out
}

func validWindow(now time.Time, s []Sample) bool {
	if len(s) < 3 || len(s) > 16 || s[len(s)-1].ObservedAt.Sub(s[0].ObservedAt) < 2*time.Second ||
		now.Sub(s[0].ObservedAt) > 10*time.Second {
		return false
	}
	radio, peer, node, boot := s[0].RF.Radio, s[0].RF.Peer, s[0].Node, s[0].Boot
	if radio == ([6]byte{}) || peer == ([6]byte{}) || node == (wmproto.NodeID{}) || boot == (wmproto.BootID{}) {
		return false
	}
	for i, x := range s {
		if x.ObservedAt.IsZero() || x.ObservedAt.After(now) || x.RF.Radio != radio || x.RF.Peer != peer ||
			x.Node != node || x.Boot != boot || i > 0 && (!x.ObservedAt.After(s[i-1].ObservedAt) ||
			x.ObservedAt.Sub(s[i-1].ObservedAt) > 3*time.Second) {
			return false
		}
	}
	return true
}

func presence(r RFObservation) uint16 {
	var m uint16
	if r.HaveAssociation {
		m |= RFHaveAssociation
	}
	if r.HaveBusy {
		m |= RFHaveBusy
	}
	if r.HaveNoise {
		m |= RFHaveNoise
	}
	if r.HaveRSSI {
		m |= RFHaveRSSI
	}
	if r.HaveRetry {
		m |= RFHaveRetry
	}
	if r.HavePMFPolicy {
		m |= RFHavePMFPolicy
	}
	if r.HaveUnprotectedDeauth {
		m |= RFHaveUnprotectedDeauth
	}
	return m
}

func gpsState(s []Sample) State {
	if len(s) == 0 {
		return Unknown
	}
	for _, x := range s {
		if !x.GPS.Expected {
			return Unknown
		}
	}
	allMissing, allDegraded, allGood := true, true, true
	for _, x := range s {
		g := x.GPS
		missing := !g.Reported
		degraded := g.Reported && (!g.FixValid || g.HDOPTenths >= 50)
		good := g.Reported && g.FixValid && g.HDOPTenths > 0 && g.HDOPTenths < 50
		allMissing = allMissing && missing
		allDegraded = allDegraded && degraded
		allGood = allGood && good
	}
	if allMissing {
		return GPSUnavailable
	}
	if allDegraded {
		return GPSDegraded
	}
	if allGood {
		return Normal
	}
	return Unknown
}

func rfState(s []Sample) State {
	if len(s) < 3 {
		return Unknown
	}
	interference, congestion, normal := true, true, true
	for _, x := range s {
		r := x.RF
		if !r.HaveAssociation || !r.Associated || !r.HaveBusy || !r.HaveNoise ||
			!r.HaveRSSI || !r.HaveRetry || r.NoiseDBm >= 0 || r.RSSIDBm >= 0 || r.RetryPermil > 1000 ||
			r.RadioReset || r.PlannedRoam {
			return Unknown
		}
		snr := int(r.RSSIDBm) - int(r.NoiseDBm)
		interference = interference && r.BusyPct >= 204 && r.NoiseDBm >= -75 && r.RetryPermil >= 160 && snr < 18
		congestion = congestion && r.BusyPct >= 204 && r.NoiseDBm <= -85 && r.RetryPermil >= 100 && snr >= 20
		normal = normal && r.BusyPct < 178 && r.NoiseDBm <= -80 && r.RetryPermil < 100 && snr >= 18
	}
	if interference {
		return RFAnomalySuspected
	}
	if congestion {
		return CongestionObserved
	}
	if normal {
		return Normal
	}
	return Unknown
}

func associationState(s []Sample) State {
	if len(s) < 3 {
		return Unknown
	}
	positive := 0
	var delta uint32
	for i, x := range s {
		r := x.RF
		if !r.HaveAssociation || !r.HavePMFPolicy || !r.PMFRequired ||
			!r.HaveUnprotectedDeauth || r.PlannedRoam || r.RadioReset {
			return Unknown
		}
		if i > 0 {
			prev := s[i-1].RF.UnprotectedDeauth
			if r.UnprotectedDeauth < prev {
				return Unknown
			} // counter reset/wrap
			step := r.UnprotectedDeauth - prev
			if step > 0 {
				positive++
			}
			delta += step
		}
	}
	if positive >= 2 && delta >= 6 {
		return ManagementAttackSuspected
	}
	if delta == 0 {
		return Normal
	}
	return Unknown
}
