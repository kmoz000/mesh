//go:build linux

package routefailover

import "testing"

func TestIndependentSingleLinkRejectsAnyAffiliatedLink(t *testing.T) {
	const bssid = "02:00:00:00:00:02"
	for _, tc := range []struct {
		name, readback string
		want           bool
	}{
		{"independent", "Connected to " + bssid + " (on single0)\n\tSSID: backup\n", true},
		{"wrong BSSID", "Connected to 02:00:00:00:00:03 (on single0)\n", false},
		{"affiliated link zero", "Connected to " + bssid + " (on single0)\n\tLink 0 BSSID 02:00:00:00:00:04\n", false},
		{"affiliated link one", "Connected to " + bssid + " (on single0)\n\tLink 1 BSSID 02:00:00:00:00:05\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := independentSingleLink(tc.readback, bssid); got != tc.want {
				t.Fatalf("independent=%v, want %v", got, tc.want)
			}
		})
	}
}
