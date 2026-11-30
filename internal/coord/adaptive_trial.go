package coord

import (
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// AdmitDegradedTrial admits exploration, not an upgrade. The exact candidate
// must separately pass radio, security, AP ownership, loop and readiness
// checks. A scan cache has no usable estimate of target capacity.
func AdmitDegradedTrial(now, reportAt time.Time, maxAge time.Duration,
	current wmproto.LinkRecord, candidate pathtelemetry.Candidate) bool {
	return MeasuredTrialReason(now, reportAt, maxAge, current, candidate, pathtelemetry.SlowServiceEvidence{}) != ""
}

// MeasuredTrialReason retains the RF qualification of the candidate and the
// fresh, bidirectional incumbent. Independently observed service latency may
// justify measuring an alternative even on a strong incumbent radio link.
func MeasuredTrialReason(now, reportAt time.Time, maxAge time.Duration,
	current wmproto.LinkRecord, candidate pathtelemetry.Candidate, service pathtelemetry.SlowServiceEvidence) string {
	if now.IsZero() || reportAt.IsZero() || reportAt.After(now) || maxAge <= 0 ||
		now.Sub(reportAt)+time.Duration(current.AgeMs)*time.Millisecond > maxAge ||
		now.Sub(reportAt)+time.Duration(candidate.AgeMS)*time.Millisecond > maxAge ||
		current.AgeMs > 3000 || candidate.AgeMS > 3000 ||
		current.Flags&wmproto.LinkApprox != 0 ||
		current.Confidence < 200 || current.Flags&wmproto.LinkBidirectional == 0 ||
		candidate.SignalDBm >= 0 || candidate.SignalDBm < -120 ||
		candidate.SignalDBm < -70 {
		return ""
	}
	// Only directly observed service trouble permits a bounded trial. The
	// retry counter saturates at 255; zero on an old report may mean unknown.
	lowSNR := current.RSSI < 0 && current.NoiseDBm < 0 &&
		int(current.RSSI)-int(current.NoiseDBm) < 18
	if current.RetryPermil >= 160 || lowSNR || (current.RSSI <= -75 && current.RSSI >= -120) {
		return "degraded_rf"
	}
	slow := service.Aged(now.Sub(reportAt))
	if slow.Valid() && time.Duration(slow.OldestAgeMS)*time.Millisecond <= maxAge {
		return "slow_service"
	}
	return ""
}
