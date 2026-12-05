// Package qsdk validates read-only measurements from the installed QSDK tools.
// Vendor survey counters are cycles/counts, not nl80211 milliseconds. This
// package performs no command execution or radio configuration.
package qsdk

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var homeSurveyRow = regexp.MustCompile(`^freq:\s*([0-9]+),\s*rx_bss:\s*([0-9]+),\s*total:\s*([0-9]+),\s*tx:\s*([0-9]+),\s*rx:\s*([0-9]+),\s*busy:\s*([0-9]+),\s*busy_ext:\s*([0-9]+)(?:,\s*timestamp:\s*([0-9]+))?$`)

var ErrHomeSurvey = errors.New("qsdk: invalid home-channel survey")

// SurveyCounters preserves the vendor's raw cycle/count values. A zero home
// frequency or total is parsed faithfully but is unavailable for comparison.
type SurveyCounters struct {
	FrequencyMHz uint32
	RXBSS        uint64
	Total        uint64
	TX           uint64
	RX           uint64
	Busy         uint64
	BusyExt      uint64
	Timestamp    uint64
	HasTimestamp bool
}

// ParseHomeSurvey reads the single home-channel row from the installed
// `wifitool IF get_chan_survey` output. Scan-channel rows are never used.
func ParseHomeSurvey(output string) (SurveyCounters, error) {
	var row string
	seenHeading := false
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "Home channel survey stats" {
			if seenHeading {
				return SurveyCounters{}, ErrHomeSurvey
			}
			seenHeading = true
			continue
		}
		if !seenHeading || line == "" {
			continue
		}
		if line == "Scan channel survey stats" {
			break
		}
		if row != "" {
			return SurveyCounters{}, ErrHomeSurvey
		}
		row = line
	}
	match := homeSurveyRow.FindStringSubmatch(row)
	if !seenHeading || match == nil {
		return SurveyCounters{}, ErrHomeSurvey
	}
	var values [8]uint64
	for i := 1; i < len(match); i++ {
		if match[i] == "" {
			continue
		}
		v, err := strconv.ParseUint(match[i], 10, 64)
		if err != nil {
			return SurveyCounters{}, ErrHomeSurvey
		}
		values[i-1] = v
	}
	if values[0] > 10_000 {
		return SurveyCounters{}, ErrHomeSurvey
	}
	return SurveyCounters{
		FrequencyMHz: uint32(values[0]), RXBSS: values[1], Total: values[2],
		TX: values[3], RX: values[4], Busy: values[5], BusyExt: values[6],
		Timestamp: values[7], HasTimestamp: match[8] != "",
	}, nil
}

// SurveySnapshot binds one raw sample to a boot, interface identity and time.
// The caller must obtain the boot ID and ifindex from the same device as the
// read-only vendor output.
type SurveySnapshot struct {
	BootID     string
	IfIndex    int
	CapturedAt time.Time
	Counters   SurveyCounters
}

// SurveyDelta retains both raw counter sets for audit. Fractions are valid
// only when Available is true. Unknown results always carry a reason.
type SurveyDelta struct {
	Source       string
	Available    bool
	Reason       string
	FrequencyMHz uint32
	ObservedAt   time.Time
	Age          time.Duration
	Before       SurveyCounters
	After        SurveyCounters
	Total        uint64
	Busy         uint64
	TX           uint64
	RX           uint64
	BusyFraction float64
	TXFraction   float64
	RXFraction   float64
}

// CompareHomeSurvey accepts a pair only when it is fresh, from one boot and
// interface on one channel, and all vendor counters advance consistently.
// maxAge bounds the latest sample's age; maxGap bounds pair spacing.
func CompareHomeSurvey(before, after SurveySnapshot, now time.Time, maxAge, maxGap time.Duration) SurveyDelta {
	out := SurveyDelta{Source: "qsdk/wifitool_get_chan_survey", Reason: "unknown",
		Before: before.Counters, After: after.Counters, ObservedAt: after.CapturedAt,
		FrequencyMHz: after.Counters.FrequencyMHz}
	unknown := func(reason string) SurveyDelta { out.Reason = reason; return out }
	if now.IsZero() || maxAge <= 0 || maxGap <= 0 || before.CapturedAt.IsZero() || after.CapturedAt.IsZero() ||
		before.CapturedAt.After(after.CapturedAt) || after.CapturedAt.After(now) {
		return unknown("invalid_time")
	}
	out.Age = now.Sub(after.CapturedAt)
	gap := after.CapturedAt.Sub(before.CapturedAt)
	if out.Age > maxAge || gap <= 0 || gap > maxGap {
		return unknown("stale_or_unmatched_window")
	}
	if before.BootID == "" || before.BootID != after.BootID || before.IfIndex <= 0 || before.IfIndex != after.IfIndex ||
		before.Counters.FrequencyMHz != after.Counters.FrequencyMHz {
		return unknown("boot_interface_or_channel_changed")
	}
	a, b := before.Counters, after.Counters
	if b.FrequencyMHz < 2_000 || b.Total == 0 || a.Total == 0 {
		return unknown("home_counters_unavailable")
	}
	if a.HasTimestamp != b.HasTimestamp || (a.HasTimestamp && b.Timestamp <= a.Timestamp) {
		return unknown("timestamp_reset_or_missing")
	}
	if b.Total < a.Total || b.Busy < a.Busy || b.TX < a.TX || b.RX < a.RX ||
		b.RXBSS < a.RXBSS || b.BusyExt < a.BusyExt {
		return unknown("counter_reset_or_wrap")
	}
	out.Total, out.Busy, out.TX, out.RX = b.Total-a.Total, b.Busy-a.Busy, b.TX-a.TX, b.RX-a.RX
	if out.Total == 0 || out.Busy > out.Total || out.TX > out.Total || out.RX > out.Total ||
		b.RXBSS-a.RXBSS > out.Total || b.BusyExt-a.BusyExt > out.Total {
		return unknown("invalid_counter_delta")
	}
	out.Available = true
	out.Reason = ""
	out.BusyFraction = float64(out.Busy) / float64(out.Total)
	out.TXFraction = float64(out.TX) / float64(out.Total)
	out.RXFraction = float64(out.RX) / float64(out.Total)
	return out
}
