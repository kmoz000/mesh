//go:build linux

package main

import (
	"os"
	"testing"
	"time"
)

// This opt-in read-only hardware check does not start wmeshd or change a radio.
// It exercises the exact source used by experimental v3 Reports.
func TestLiveOwnedAPPMFReadback(t *testing.T) {
	socket := os.Getenv("WMESH_LIVE_AP_SOCKET")
	if socket == "" {
		t.Skip("set WMESH_LIVE_AP_SOCKET for a guarded device readback")
	}
	source := pathAPSourceForSocket(0, socket)
	identity, err := source.read(500 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if identity.SSID != os.Getenv("WMESH_LIVE_AP_SSID") ||
		!identity.PMFKnown || identity.PMF != 2 {
		t.Fatalf("owned AP PMF not corroborated: BSSID=%x SSID=%q PMFKnown=%v PMF=%d",
			identity.BSSID, identity.SSID, identity.PMFKnown, identity.PMF)
	}
}
