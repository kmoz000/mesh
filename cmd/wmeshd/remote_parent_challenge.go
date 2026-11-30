package main

import (
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

// remoteParentChallenge records one controller-issued exchange after the
// child's terminal outcome. It is a verifier only: live issuance remains
// disabled until an AP worker can guarantee a fresh read after the Query.
type remoteParentChallenge struct {
	child      wmproto.NodeID
	parent     wmproto.NodeID
	parentBoot wmproto.BootID
	parentSeq  uint64
	challenge  wmproto.ExchangeID
	bssid      [6]byte
	station    [6]byte
	outcomeAt  time.Time
	issuedAt   time.Time
}

func newRemoteParentChallenge(child, parent wmproto.NodeID, parentBoot wmproto.BootID,
	parentSeq uint64, challenge wmproto.ExchangeID, bssid, station [6]byte,
	outcomeAt, issuedAt time.Time) (remoteParentChallenge, bool) {
	if child == (wmproto.NodeID{}) || parent == (wmproto.NodeID{}) || child == parent ||
		parentBoot == (wmproto.BootID{}) || parentSeq == 0 || challenge == (wmproto.ExchangeID{}) ||
		!validPathMAC(bssid) || !validPathMAC(station) || bssid == station ||
		outcomeAt.IsZero() || !issuedAt.After(outcomeAt) {
		return remoteParentChallenge{}, false
	}
	return remoteParentChallenge{child: child, parent: parent, parentBoot: parentBoot,
		parentSeq: parentSeq, challenge: challenge, bssid: bssid, station: station,
		outcomeAt: outcomeAt, issuedAt: issuedAt}, true
}

// matches requires an authenticated parent Report with an exact challenged
// proof record and an independently configured child-to-STA-MAC binding. A
// later Report carrying the ordinary cached ParentStations TLV cannot pass.
func (c remoteParentChallenge) matches(parent controller.Node,
	bindings map[wmproto.NodeID][6]byte, now time.Time) bool {
	if c.challenge == (wmproto.ExchangeID{}) || c.issuedAt.IsZero() ||
		!c.issuedAt.After(c.outcomeAt) || parent.ID != c.parent || parent.Boot != c.parentBoot ||
		parent.Sequence <= c.parentSeq || !parent.HasPathTelemetry ||
		parent.LastReport.IsZero() || parent.LastReport.Before(c.issuedAt) ||
		!freshPathReport(parent, now, 3*time.Second) ||
		bindings[c.child] != c.station {
		return false
	}
	p := parent.PathTelemetry.ParentProof
	if !p.Present || p.Challenge != c.challenge || p.BSSID != c.bssid ||
		p.StationMAC != c.station || now.Sub(parent.LastReport)+time.Duration(p.AgeMS)*time.Millisecond > 3*time.Second {
		return false
	}
	owned := 0
	for i := 0; i < parent.PathTelemetry.NumAPBSS && i < len(parent.PathTelemetry.APBSS); i++ {
		if parent.PathTelemetry.APBSS[i].BSSID == c.bssid {
			owned++
		}
	}
	return owned == 1
}
