package steering

import "encoding/binary"

const (
	CategoryWNM  = 10
	ActionBTMReq = 7

	neighborReportTag = 52
	neighborFixedLen  = 13

	// BSS Transition Candidate Preference subelement (IEEE 802.11-2016
	// 9.4.2.37, subelement ID 3): 1-byte preference, 0 = excluded, 255 = best.
	candidatePrefSubelemID  = 3
	candidatePrefSubelemLen = 1

	// btmFixedLen is Category + Action + Dialog Token + Request Mode +
	// Disassociation Timer (2) + Validity Interval.
	btmFixedLen = 7

	// mgmtHeaderLen is the 802.11 management MAC header: FC(2) Duration(2)
	// DA(6) SA(6) BSSID(6) SeqCtl(2).
	mgmtHeaderLen = 24

	// FrameControlAction is the Frame Control field of a management action
	// frame (type 0, subtype 13), as a little-endian uint16.
	FrameControlAction = 0x00d0
)

// BTM Request Mode field bits (IEEE 802.11-2016 9.6.14.9, Figure 9-924).
// These match hostapd's WNM_BSS_TM_REQ_* definitions.
const (
	ReqModePrefCandListIncluded byte = 1 << 0 // candidate list is a preferred list
	ReqModeAbridged             byte = 1 << 1
	ReqModeDisassocImminent     byte = 1 << 2
	ReqModeBSSTerminationIncl   byte = 1 << 3 // requires a 12-byte BSS Termination Duration field
	ReqModeESSDisassocImminent  byte = 1 << 4 // requires a Session Information URL field
)

// Neighbor is a BSS Transition Candidate entry in the neighbor report.
type Neighbor struct {
	BSSID     [6]byte
	BSSIDInfo uint32
	OperClass byte
	Channel   byte
	PhyType   byte

	// Preference, when non-zero, appends a BSS Transition Candidate
	// Preference subelement with this value. Set it on every candidate when
	// the request carries ReqModePrefCandListIncluded. 0 omits the subelement
	// (a preference of 0 means "excluded" and is never useful in a request).
	Preference byte
}

// elemLen returns the Neighbor Report element body length for n.
func (n Neighbor) elemLen() int {
	l := neighborFixedLen
	if n.Preference != 0 {
		l += 2 + candidatePrefSubelemLen
	}
	return l
}

// Bytes encodes the 13-byte fixed part of a Neighbor Report element
// (without the element ID and length header, and without subelements).
func (n Neighbor) Bytes() []byte {
	b := make([]byte, neighborFixedLen)
	n.putFixed(b)
	return b
}

func (n Neighbor) putFixed(b []byte) {
	copy(b[0:6], n.BSSID[:])
	binary.LittleEndian.PutUint32(b[6:10], n.BSSIDInfo)
	b[10] = n.OperClass
	b[11] = n.Channel
	b[12] = n.PhyType
}

// BTMFrame builds a raw 802.11v BSS Transition Management Request action
// frame body (the payload after the 802.11 MAC header). reqMode must not set
// ReqModeBSSTerminationIncl or ReqModeESSDisassocImminent: the optional
// fields those bits require are not emitted.
func BTMFrame(dialogToken byte, reqMode byte, disassocTimer uint16, validityInterval byte, neighbors []Neighbor) []byte {
	n := btmFixedLen
	for i := range neighbors {
		n += 2 + neighbors[i].elemLen()
	}
	buf := make([]byte, n)
	buf[0] = CategoryWNM
	buf[1] = ActionBTMReq
	buf[2] = dialogToken
	buf[3] = reqMode
	binary.LittleEndian.PutUint16(buf[4:6], disassocTimer)
	buf[6] = validityInterval
	off := btmFixedLen
	for i := range neighbors {
		nb := &neighbors[i]
		buf[off] = neighborReportTag
		buf[off+1] = byte(nb.elemLen())
		nb.putFixed(buf[off+2 : off+2+neighborFixedLen])
		off += 2 + neighborFixedLen
		if nb.Preference != 0 {
			buf[off] = candidatePrefSubelemID
			buf[off+1] = candidatePrefSubelemLen
			buf[off+2] = nb.Preference
			off += 2 + candidatePrefSubelemLen
		}
	}
	return buf
}

// BTMActionFrame builds a complete 802.11 action frame (24-byte MAC header
// followed by the BTM Request body) ready for NL80211_CMD_FRAME. ownMAC is
// the transmitting interface's address and is used for both SA and BSSID:
// cfg80211 rejects a frame whose SA differs from the interface address
// (EINVAL) and, on AP and mesh-point interfaces, also requires BSSID to
// match. The Sequence Control field is left zero for the driver to fill.
//
// Request translation: Abridged sets ReqModeAbridged; DisassocTimer > 0 sets
// ReqModeDisassocImminent and the timer (clamped to 65535 TBTTs);
// Preferred with at least one target sets ReqModePrefCandListIncluded and
// gives the targets descending preferences starting at 255. ValidInterval
// outside 1..255 falls back to 255.
func BTMActionFrame(ownMAC, staMAC [6]byte, dialogToken byte, req Request) []byte {
	var reqMode byte
	if req.Abridged {
		reqMode |= ReqModeAbridged
	}
	timer := req.DisassocTimer
	if timer > 0 {
		reqMode |= ReqModeDisassocImminent
		if timer > 0xffff {
			timer = 0xffff
		}
	} else {
		timer = 0
	}
	validInterval := byte(0xff)
	if req.ValidInterval > 0 && req.ValidInterval < 256 {
		validInterval = byte(req.ValidInterval)
	}
	pref := req.Preferred && len(req.Targets) > 0
	if pref {
		reqMode |= ReqModePrefCandListIncluded
	}
	nbs := make([]Neighbor, len(req.Targets))
	for i, t := range req.Targets {
		nbs[i] = Neighbor{
			BSSID:     t.BSSID,
			OperClass: t.OperClass,
			Channel:   t.Channel,
			PhyType:   t.PhyType,
		}
		if pref {
			p := 255 - i
			if p < 1 {
				p = 1
			}
			nbs[i].Preference = byte(p)
		}
	}
	body := BTMFrame(dialogToken, reqMode, uint16(timer), validInterval, nbs)

	frame := make([]byte, mgmtHeaderLen+len(body))
	binary.LittleEndian.PutUint16(frame[0:2], FrameControlAction)
	// Duration/ID (2-4) = 0
	copy(frame[4:10], staMAC[:])  // DA
	copy(frame[10:16], ownMAC[:]) // SA
	copy(frame[16:22], ownMAC[:]) // BSSID
	// Sequence Control (22-24) = 0, filled by the driver
	copy(frame[mgmtHeaderLen:], body)
	return frame
}
