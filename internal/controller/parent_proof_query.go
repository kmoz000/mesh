package controller

import (
	"time"

	"wantasticmesh/internal/wmproto"
)

// BuildParentProofQuery issues a v3-only, exact AP/station challenge to one
// authenticated parent boot. The caller must send the resulting datagram and
// retain the returned exchange with its own post-outcome issue timestamp.
// This method never enables remote trial issuance or resolution by itself.
func (c *Controller) BuildParentProofQuery(id wmproto.NodeID, bssid, station [6]byte,
	dst []byte, now time.Time) (wmproto.ExchangeID, int, error) {
	var zero wmproto.ExchangeID
	if c == nil || !c.protocolV3 || now.IsZero() ||
		bssid == ([6]byte{}) || bssid[0]&1 != 0 ||
		station == ([6]byte{}) || station[0]&1 != 0 || bssid == station {
		return zero, 0, ErrPathNotReady
	}
	cfg := c.findAgent(id)
	node := c.find(id)
	if cfg == nil || node == nil || !node.HasPathTelemetry || node.TelemetryStale ||
		node.Boot == (wmproto.BootID{}) || node.Sequence == 0 ||
		node.LastReport.IsZero() || node.LastReport.After(now) || now.Sub(node.LastReport) > 3*time.Second {
		return zero, 0, ErrPathNotReady
	}
	boot, seq, ok := c.ex.PinnedTarget(id)
	if !ok || !cfg.havePinned || cfg.pinnedBoot != boot || node.Boot != boot ||
		c.ex.Unanswered(id) {
		return zero, 0, ErrPathNotReady
	}
	k := cfg.pinnedKey
	codec := cfg.keys[k].codec
	if !cfg.haveSess || cfg.sessKey != k || cfg.sessBoot != boot || cfg.sessPub != cfg.pinnedPub {
		if err := c.deriveSession(codec, boot, &cfg.pinnedPub); err != nil {
			return zero, 0, err
		}
		cfg.haveSess, cfg.sessKey, cfg.sessBoot, cfg.sessPub = true, k, boot, cfg.pinnedPub
	}
	chal, err := c.challenge()
	if err != nil {
		return zero, 0, err
	}
	var bodyBuf [wmproto.QueryBodySizeV3]byte
	body, err := wmproto.AppendQueryV3(bodyBuf[:0], &wmproto.QueryBodyV3{
		QueryBody:      wmproto.QueryBody{AgentBoot: boot, AgentSeq: seq, CtrlPub: c.pub},
		HasParentProof: true, ParentBSSID: bssid, StationMAC: station})
	if err != nil {
		return zero, 0, err
	}
	if err := c.ex.IssueChallenge(id, chal, now); err != nil {
		return zero, 0, err
	}
	cfg.outSeq++
	h := wmproto.Header{Type: wmproto.Query, Network: c.network, Sender: c.self,
		Boot: c.boot, Exchange: chal, Sequence: cfg.outSeq,
		KeyID: cfg.keys[k].keyID}
	n, err := codec.EncodeV3(dst, h, body, wmproto.MaxVersion)
	if err != nil {
		return zero, 0, err
	}
	return chal, n, nil
}
