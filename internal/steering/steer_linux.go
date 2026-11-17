//go:build linux

package steering

import (
	"time"

	"wantasticmesh/internal/nl80211"
)

// Commander is satisfied by hostapd.Conn (and by test doubles). It sends one
// command over the control socket and expects "OK" back.
type Commander interface {
	RequestOK(cmd string, timeout time.Duration) error
}

// Steer issues a BSS_TM_REQ to the hostapd interface behind conn, asking the
// station in req to transition. The command is built from req.Command().
func Steer(conn Commander, req Request) error {
	return conn.RequestOK(req.Command(), 3*time.Second)
}

// SteerRaw sends a BSS_TM_REQ as a raw 802.11 action frame via nl80211
// CMD_FRAME. This path is for mesh-point interfaces not managed by hostapd.
// ownMAC is the address of the interface ifindex (SA/BSSID of the frame;
// cfg80211 rejects any other SA). freqMHz may be 0 to use the interface's
// current channel. req.StaMAC is the destination station.
func SteerRaw(ifindex int, freqMHz uint32, ownMAC [6]byte, dialogToken byte, req Request) error {
	frame := BTMActionFrame(ownMAC, req.StaMAC, dialogToken, req)
	_, err := nl80211.SendFrame(ifindex, freqMHz, frame)
	return err
}
