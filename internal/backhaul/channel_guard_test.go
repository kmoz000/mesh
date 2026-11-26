//go:build linux

package backhaul

import (
	"strings"
	"testing"

	"wantasticmesh/internal/nl80211"
)

func TestAPChannelGuardRejectsObservedT2Mismatch(t *testing.T) {
	ath1 := nl80211.Interface{Ifindex: 27, Name: "ath1", Wiphy: 2,
		Type: nl80211.InterfaceTypeAP, FreqMHz: 5580, HaveFreq: true}
	if err := checkAPChannel(2, 5745, []nl80211.Interface{ath1}); err == nil ||
		!strings.Contains(err.Error(), "5580 MHz") || !strings.Contains(err.Error(), "5745 MHz") {
		t.Fatalf("T2 channel mismatch was accepted or not explained: %v", err)
	}
	if err := checkAPChannel(2, 5580, []nl80211.Interface{ath1}); err != nil {
		t.Fatalf("same-channel station rejected: %v", err)
	}
	if err := checkAPChannel(2, 0, []nl80211.Interface{ath1}); err == nil {
		t.Fatal("concurrent AP/STA accepted without pinned station frequency")
	}
	ath1.HaveFreq = false
	if err := checkAPChannel(2, 5580, []nl80211.Interface{ath1}); err == nil {
		t.Fatal("unreported AP channel was treated as compatible")
	}
	if err := checkAPChannel(3, 5745, []nl80211.Interface{ath1}); err != nil {
		t.Fatalf("unrelated radio blocked: %v", err)
	}
	ath1.Type = 2 // a station is not an AP channel constraint for this guard
	if err := checkAPChannel(2, 0, []nl80211.Interface{ath1}); err != nil {
		t.Fatalf("radio without AP blocked: %v", err)
	}
}
