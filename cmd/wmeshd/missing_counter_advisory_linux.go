package main

import (
	"time"

	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
)

const advisoryMaxAge = 6 * time.Second

type associationStamp struct {
	bootNS  uint64
	seconds uint32
}

func (s associationStamp) available() bool { return s.bootNS != 0 || s.seconds != 0 }

func (s associationStamp) continues(old associationStamp, elapsed time.Duration) bool {
	if elapsed < 0 {
		return false
	}
	if s.bootNS != 0 || old.bootNS != 0 {
		return s.bootNS != 0 && s.bootNS == old.bootNS
	}
	if s.seconds == 0 || old.seconds == 0 || s.seconds < old.seconds {
		return false
	}
	// CONNECTED_TIME is rounded to whole seconds. Bound quantization
	// explicitly; a newly associated station cannot inherit an older head.
	growth := time.Duration(s.seconds-old.seconds) * time.Second
	return (growth - elapsed).Abs() < time.Second
}

type advisoryState struct {
	association associationStamp
	head        *predict.RuleStudent
	trained     time.Time
	rank        uint8
	result      *missingCounterAdvisory
}

func (s *linkHealthState) forgetRuleStudent() {
	s.student = nil
	s.studentSamples = 0
	s.advisory = advisoryState{}
}

func (a *advisoryState) missing(s nlwifi.Station, base *predict.MLPV2, window []predict.ObservationV2, f predict.FeaturesV2, now time.Time) {
	age := now.Sub(a.trained)
	a.result = nil
	if a.head == nil || base == nil || !s.HaveInactive || !s.HaveSignal || s.SignalDBm >= 0 || !s.HaveTx || s.TxBitrate100kbps == 0 ||
		!s.HaveTxPackets || !s.HaveTxRetries || s.HaveTxFailed ||
		age <= 0 || age > advisoryMaxAge || a.rank >= 3 || !predict.V2WindowReady(window) ||
		f[17] != 256 || f[22] != 256 || f[23] != 256 || f[24] != 0 || f[5] != 128 {
		*a = advisoryState{}
		return
	}
	if time.Duration(s.InactiveMs)*time.Millisecond > advisoryMaxAge {
		prev, cur := window[len(window)-2], window[len(window)-1]
		if !prev.HasRXBytes || !cur.HasRXBytes || !cur.ReceivedSince(prev.Observation, uint32(advisoryMaxAge.Milliseconds())) {
			*a = advisoryState{}
			return
		}
	}
	a.rank++
	raw := a.head.Predict(base, f)
	floor := predict.VisibleSeverityFloor(window, true) // every retained sample passed HaveSignal
	class := max(raw, floor.Severity)
	a.result = &missingCounterAdvisory{
		Source: "retained_rule_student_missing_tx_failed", Class: class,
		FloorSource:     "current_visible_deterministic_rules",
		RawStudentClass: raw, VisibleSeverityFloor: floor.Severity,
		VisibleRuleBits: floor.Triggered,
		MissingSamples:  a.rank, AgeMS: age.Milliseconds(),
	}
}
