//go:build linux

package nlwifi

import "testing"

func TestSurveyModelAvailabilityRequiresDriverPresence(t *testing.T) {
	s := Survey{FreqMHz: 6595, NoiseDBm: -90, ActiveMs: 100, BusyMs: 0,
		HaveFreq: true, HaveNoise: true, HaveTime: true, HaveBusy: true}
	if !s.CompleteForModel() {
		t.Fatal("reported zero busy duration must remain valid")
	}
	s.HaveBusy = false
	if s.CompleteForModel() {
		t.Fatal("missing busy counter treated as idle")
	}
	s.HaveBusy = true
	s.BusyMs = 101
	if s.CompleteForModel() {
		t.Fatal("busy time beyond active interval accepted")
	}
	s.BusyMs = 0
	s.HaveNoise = false
	if s.CompleteForModel() {
		t.Fatal("missing noise treated as measured")
	}
}
