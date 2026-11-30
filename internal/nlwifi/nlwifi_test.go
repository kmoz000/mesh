//go:build linux

package nlwifi

import (
	"testing"

	"wantasticmesh/internal/nl80211"
)

func TestConvertNormalizesPositiveVendorRSSI(t *testing.T) {
	t.Setenv("WMESH_QCA_RSSI_MAGNITUDE", "1")
	got := convert(nl80211.Station{SignalDBm: 48, Have: nl80211.StationHasSignal})
	if got.SignalDBm != -48 || !got.HaveSignal {
		t.Fatalf("positive vendor RSSI was not normalized: %+v", got)
	}
}

func TestUnknownPositiveSignalIsNotInventedDBm(t *testing.T) {
	t.Setenv("WMESH_QCA_RSSI_MAGNITUDE", "")
	got := convert(nl80211.Station{SignalDBm: 48, Have: nl80211.StationHasSignal})
	if got.HaveSignal || got.SignalDBm != 0 {
		t.Fatalf("unqualified signal claimed as dBm: %+v", got)
	}
}

func TestConvertPreservesSignedRSSIAndUnknown(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   nl80211.Station
		want int8
		have bool
	}{
		{name: "signed", in: nl80211.Station{SignalDBm: -51, Have: nl80211.StationHasSignal}, want: -51, have: true},
		{name: "unknown", in: nl80211.Station{SignalDBm: 0}, want: 0, have: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := convert(tc.in)
			if got.SignalDBm != tc.want || got.HaveSignal != tc.have {
				t.Fatalf("convert() = %+v, want signal=%d have=%t", got, tc.want, tc.have)
			}
		})
	}
}

func TestConvertInactivityPresence(t *testing.T) {
	if convert(nl80211.Station{}).HaveInactive || !convert(nl80211.Station{Have: nl80211.StationHasInactive}).HaveInactive {
		t.Fatal("lost distinction between zero and omitted inactivity")
	}
}
