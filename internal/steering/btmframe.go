package steering

import "encoding/binary"

const (
	CategoryWNM  = 10
	ActionBTMReq = 7

	neighborReportTag = 52
	neighborFixedLen  = 13
)

// Neighbor is a BSS Transition Candidate entry in the neighbor report.
type Neighbor struct {
	BSSID     [6]byte
	BSSIDInfo uint32
	OperClass byte
	Channel   byte
	PhyType   byte
}

// Bytes encodes the 13-byte fixed part of a Neighbor Report element
// (without the element ID and length header).
func (n Neighbor) Bytes() []byte {
	b := make([]byte, neighborFixedLen)
	copy(b[0:6], n.BSSID[:])
	binary.LittleEndian.PutUint32(b[6:10], n.BSSIDInfo)
	b[10] = n.OperClass
	b[11] = n.Channel
	b[12] = n.PhyType
	return b
}

// BTMFrame builds a raw 802.11v BSS Transition Management Request action
// frame body (the payload after the 802.11 MAC header).
func BTMFrame(dialogToken byte, reqMode byte, disassocTimer uint16, validityInterval byte, neighbors []Neighbor) []byte {
	// 7 fixed bytes + (2 header + 13 body) per neighbor
	n := 7 + len(neighbors)*(2+neighborFixedLen)
	buf := make([]byte, n)
	buf[0] = CategoryWNM
	buf[1] = ActionBTMReq
	buf[2] = dialogToken
	buf[3] = reqMode
	binary.LittleEndian.PutUint16(buf[4:6], disassocTimer)
	buf[6] = validityInterval
	off := 7
	for i := range neighbors {
		buf[off] = neighborReportTag
		buf[off+1] = neighborFixedLen
		copy(buf[off+2:off+8], neighbors[i].BSSID[:])
		binary.LittleEndian.PutUint32(buf[off+8:off+12], neighbors[i].BSSIDInfo)
		buf[off+12] = neighbors[i].OperClass
		buf[off+13] = neighbors[i].Channel
		buf[off+14] = neighbors[i].PhyType
		off += 2 + neighborFixedLen
	}
	return buf
}
