package qsdk

import (
	"strings"
	"testing"
	"time"
)

const surveyOutput = `Home channel survey stats
freq: 6595, rx_bss: 10, total: 10000, tx: 100, rx: 200, busy: 400, busy_ext: 0, timestamp: 100
Scan channel survey stats
freq: 5180, rx_bss: 0, total: 999999, tx: 0, rx: 0, busy: 999999, busy_ext: 0
`

func TestParseHomeSurveyOnlyHomeRow(t *testing.T) {
	got, err := ParseHomeSurvey(surveyOutput)
	if err != nil || got.FrequencyMHz != 6595 || got.Total != 10000 || got.Busy != 400 ||
		got.TX != 100 || got.RX != 200 || got.RXBSS != 10 || !got.HasTimestamp || got.Timestamp != 100 {
		t.Fatalf("parsed home row: %+v, %v", got, err)
	}
	zero, err := ParseHomeSurvey("Home channel survey stats\nfreq: 0, rx_bss: 0, total: 0, tx: 0, rx: 0, busy: 0, busy_ext: 0\n")
	if err != nil || zero.FrequencyMHz != 0 || zero.Total != 0 {
		t.Fatalf("zero home row should parse as unavailable evidence: %+v, %v", zero, err)
	}
}

func TestParseHomeSurveySavedQSDKRow(t *testing.T) {
	// Sanitized exact home row from the saved T2 survey-v3 capture.
	output := "Home channel survey stats\n" +
		"freq: 6595, rx_bss:    124058891, total: 188339972704, tx:   2566015052, rx:   2330298363, busy:   5115739020, busy_ext:            0, timestamp:   2275577232\n" +
		"Scan channel survey stats\n"
	got, err := ParseHomeSurvey(output)
	if err != nil || got.FrequencyMHz != 6595 || got.RXBSS != 124058891 ||
		got.Total != 188339972704 || got.Busy != 5115739020 ||
		!got.HasTimestamp || got.Timestamp != 2275577232 {
		t.Fatalf("saved QSDK row: %+v, %v", got, err)
	}
}

func TestParseHomeSurveyRejectsMalformedOrAmbiguous(t *testing.T) {
	for _, tc := range []struct{ name, output string }{
		{"no home heading", strings.Replace(surveyOutput, "Home channel survey stats", "Other stats", 1)},
		{"duplicate home row", strings.Replace(surveyOutput, "Scan channel survey stats", "freq: 6595, rx_bss: 11, total: 10001, tx: 100, rx: 200, busy: 400, busy_ext: 0\nScan channel survey stats", 1)},
		{"duplicate home heading", strings.Replace(surveyOutput, "Scan channel survey stats", "Home channel survey stats\nScan channel survey stats", 1)},
		{"negative counter", strings.Replace(surveyOutput, "busy: 400", "busy: -1", 1)},
		{"overflow counter", strings.Replace(surveyOutput, "total: 10000", "total: 18446744073709551616", 1)},
		{"wrong field", strings.Replace(surveyOutput, "rx_bss:", "rxbss:", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseHomeSurvey(tc.output); err == nil {
				t.Fatal("unqualified home row parsed")
			}
		})
	}
}

func surveyPair() (SurveySnapshot, SurveySnapshot, time.Time) {
	now := time.Unix(1_800_000_000, 0)
	before := SurveySnapshot{BootID: "a01ba42e-d416-4c67-aec6-740f261a75d2", IfIndex: 79,
		CapturedAt: now.Add(-6 * time.Second), Counters: SurveyCounters{FrequencyMHz: 6595,
			RXBSS: 10, Total: 10_000, TX: 100, RX: 200, Busy: 400, Timestamp: 100, HasTimestamp: true}}
	after := SurveySnapshot{BootID: before.BootID, IfIndex: before.IfIndex,
		CapturedAt: now.Add(-time.Second), Counters: SurveyCounters{FrequencyMHz: 6595,
			RXBSS: 20, Total: 15_000, TX: 200, RX: 400, Busy: 900, Timestamp: 105, HasTimestamp: true}}
	return before, after, now
}

func TestCompareHomeSurveyValidAndZeroBusy(t *testing.T) {
	a, b, now := surveyPair()
	got := CompareHomeSurvey(a, b, now, 10*time.Second, 10*time.Second)
	if !got.Available || got.Reason != "" || got.Source != "qsdk/wifitool_get_chan_survey" ||
		got.Total != 5_000 || got.Busy != 500 || got.BusyFraction != 0.1 ||
		got.TXFraction != 0.02 || got.RXFraction != 0.04 || got.Age != time.Second ||
		got.Before.Total != 10_000 || got.After.Total != 15_000 {
		t.Fatalf("valid delta: %+v", got)
	}
	b.Counters.Busy = a.Counters.Busy
	got = CompareHomeSurvey(a, b, now, 10*time.Second, 10*time.Second)
	if !got.Available || got.BusyFraction != 0 {
		t.Fatalf("reported zero busy must remain available: %+v", got)
	}
	a.Counters.HasTimestamp, b.Counters.HasTimestamp = false, false
	a.Counters.Timestamp, b.Counters.Timestamp = 0, 0
	got = CompareHomeSurvey(a, b, now, 10*time.Second, 10*time.Second)
	if !got.Available || got.BusyFraction != 0 {
		t.Fatalf("both timestamps absent are accepted when the captured time window and counters qualify: %+v", got)
	}
}

func TestCompareHomeSurveyUnknownCases(t *testing.T) {
	tests := []struct {
		name   string
		change func(*SurveySnapshot, *SurveySnapshot, *time.Time)
		want   string
	}{
		{"zero home counters", func(a, b *SurveySnapshot, _ *time.Time) { a.Counters.FrequencyMHz, b.Counters.FrequencyMHz = 0, 0 }, "home_counters_unavailable"},
		{"same boot required", func(_, b *SurveySnapshot, _ *time.Time) { b.BootID = "different" }, "boot_interface_or_channel_changed"},
		{"same ifindex required", func(_, b *SurveySnapshot, _ *time.Time) { b.IfIndex++ }, "boot_interface_or_channel_changed"},
		{"same channel required", func(_, b *SurveySnapshot, _ *time.Time) { b.Counters.FrequencyMHz = 5745 }, "boot_interface_or_channel_changed"},
		{"fresh result required", func(_, b *SurveySnapshot, now *time.Time) { *now = b.CapturedAt.Add(time.Minute) }, "stale_or_unmatched_window"},
		{"future latest capture", func(_, b *SurveySnapshot, now *time.Time) { b.CapturedAt = now.Add(time.Second) }, "invalid_time"},
		{"future first capture", func(a, _ *SurveySnapshot, now *time.Time) { a.CapturedAt = now.Add(time.Second) }, "invalid_time"},
		{"bounded pair gap", func(a, _ *SurveySnapshot, _ *time.Time) { a.CapturedAt = a.CapturedAt.Add(-time.Minute) }, "stale_or_unmatched_window"},
		{"counter reset", func(_, b *SurveySnapshot, _ *time.Time) { b.Counters.Total = 9_999 }, "counter_reset_or_wrap"},
		{"counter stall", func(a, b *SurveySnapshot, _ *time.Time) { b.Counters.Total = a.Counters.Total }, "invalid_counter_delta"},
		{"busy exceeds elapsed total", func(_, b *SurveySnapshot, _ *time.Time) { b.Counters.Busy = 5_401 }, "invalid_counter_delta"},
		{"timestamp stall", func(a, b *SurveySnapshot, _ *time.Time) { b.Counters.Timestamp = a.Counters.Timestamp }, "timestamp_reset_or_missing"},
		{"timestamp absent in one row", func(_, b *SurveySnapshot, _ *time.Time) { b.Counters.HasTimestamp = false }, "timestamp_reset_or_missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, b, now := surveyPair()
			tc.change(&a, &b, &now)
			got := CompareHomeSurvey(a, b, now, 10*time.Second, 10*time.Second)
			if got.Available || got.Reason != tc.want || got.Source == "" {
				t.Fatalf("delta=%+v; want unavailable %q", got, tc.want)
			}
		})
	}
}
