//go:build linux

package vendorie

import (
	"time"

	"wantasticmesh/internal/hostapd"
)

// Compile-time assertion: *hostapd.Conn implements Commander.
var _ Commander = (*hostapd.Conn)(nil)

// Inject builds the WantasticMesh vendor IE and sets it on the BSS via the
// hostapd control socket, then issues UPDATE_BEACON so the new IE appears
// in the next beacon frame.
func Inject(conn Commander, role byte, networkID [8]byte, caps Capabilities) error {
	ie := Build(role, networkID, caps)
	hex := Hex(ie)
	if err := conn.RequestOK("SET vendor_elements "+hex, 2*time.Second); err != nil {
		return err
	}
	return conn.RequestOK("UPDATE_BEACON", 2*time.Second)
}

// Clear removes the vendor IE from beacons by setting an empty
// vendor_elements value and updating the beacon.
func Clear(conn Commander) error {
	if err := conn.RequestOK("SET vendor_elements ", 2*time.Second); err != nil {
		return err
	}
	return conn.RequestOK("UPDATE_BEACON", 2*time.Second)
}
