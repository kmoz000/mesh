//go:build linux

package steering

import (
	"encoding/binary"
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
func SteerRaw(ifindex int, freqMHz uint32, staMac [6]byte, dialogToken byte, req Request) error {
	var reqMode byte
	if req.Abridged {
		reqMode |= 0x10
	}
	if req.DisassocTimer > 0 {
		reqMode |= 0x04
	}
	var validInterval byte = 0xff
	if req.ValidInterval > 0 && req.ValidInterval < 256 {
		validInterval = byte(req.ValidInterval)
	}
	nbs := make([]Neighbor, len(req.Targets))
	for i, t := range req.Targets {
		nbs[i] = Neighbor{
			BSSID:     t.BSSID,
			OperClass: t.OperClass,
			Channel:   t.Channel,
			PhyType:   t.PhyType,
		}
	}
	body := BTMFrame(dialogToken, reqMode, uint16(req.DisassocTimer), validInterval, nbs)

	// 802.11 MAC header for action frame: 24 bytes
	// Frame Control 0x00d0 = action frame (subtype 13, type 0 management)
	frame := make([]byte, 24+len(body))
	binary.LittleEndian.PutUint16(frame[0:2], 0x00d0) // frame control
	// Duration/ID = 0
	copy(frame[4:10], staMac[:])  // DA = station
	// SA (bytes 10-16) and BSSID (bytes 16-22) left zero; the kernel fills them
	copy(frame[24:], body)

	_, err := nl80211.SendFrame(ifindex, freqMHz, frame)
	return err
}
