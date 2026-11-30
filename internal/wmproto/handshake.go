package wmproto

import "encoding/binary"

// Handshake bodies. v1 gives the three control messages fixed bodies so each
// side can prove it has seen the other's current boot, and so both can agree
// on a session key:
//
//	Announce  agent's ephemeral X25519 public key for this boot
//	Query     the agent boot and newest agent sequence the controller has
//	          authenticated, plus the controller's ephemeral public key
//	Ack       the boot and sequence of the Report being acknowledged
//
// A recorded Query cannot be replayed after the agent has moved on, because
// its echo is no longer the newest; a recorded Ack cannot vouch for a later
// Report, because it names a different sequence.
const (
	PubKeySize       = 32
	AnnounceBodySize = PubKeySize
	QueryBodySize    = 8 + 8 + PubKeySize
	QueryBodySizeV3  = QueryBodySize + 1 + 6 + 6
	AckBodySize      = 8 + 8
)

// QueryBody is the decoded body of a Query.
type QueryBody struct {
	AgentBoot BootID
	AgentSeq  uint64
	CtrlPub   [PubKeySize]byte
}

// QueryBodyV3 preserves the v2 prefix and optionally names one exact parent
// AP/station pair for a post-outcome, off-loop fresh read. An absent request
// has all-zero appended bytes. The Query header Exchange is its nonce.
type QueryBodyV3 struct {
	QueryBody
	HasParentProof bool
	ParentBSSID    [6]byte
	StationMAC     [6]byte
}

func AppendQueryV3(dst []byte, q *QueryBodyV3) ([]byte, error) {
	if q == nil || q.AgentBoot == (BootID{}) || q.AgentSeq == 0 ||
		(q.HasParentProof && (!validHandshakeMAC(q.ParentBSSID) || !validHandshakeMAC(q.StationMAC) || q.ParentBSSID == q.StationMAC)) ||
		(!q.HasParentProof && (q.ParentBSSID != ([6]byte{}) || q.StationMAC != ([6]byte{}))) {
		return dst, ErrBody
	}
	dst = AppendQuery(dst, &q.QueryBody)
	if q.HasParentProof {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	dst = append(dst, q.ParentBSSID[:]...)
	dst = append(dst, q.StationMAC[:]...)
	return dst, nil
}

func ParseQueryV3(body []byte, q *QueryBodyV3) error {
	if q == nil || len(body) != QueryBodySizeV3 {
		return ErrBody
	}
	var parsed QueryBodyV3
	if err := ParseQuery(body[:QueryBodySize], &parsed.QueryBody); err != nil {
		return err
	}
	if body[QueryBodySize] > 1 {
		return ErrBody
	}
	parsed.HasParentProof = body[QueryBodySize] == 1
	copy(parsed.ParentBSSID[:], body[QueryBodySize+1:QueryBodySize+7])
	copy(parsed.StationMAC[:], body[QueryBodySize+7:])
	if parsed.AgentBoot == (BootID{}) || parsed.AgentSeq == 0 ||
		(parsed.HasParentProof && (!validHandshakeMAC(parsed.ParentBSSID) || !validHandshakeMAC(parsed.StationMAC) || parsed.ParentBSSID == parsed.StationMAC)) ||
		(!parsed.HasParentProof && (parsed.ParentBSSID != ([6]byte{}) || parsed.StationMAC != ([6]byte{}))) {
		return ErrBody
	}
	*q = parsed
	return nil
}

func validHandshakeMAC(m [6]byte) bool { return m != ([6]byte{}) && m[0]&1 == 0 }

// AckBody is the decoded body of an Ack.
type AckBody struct {
	AgentBoot BootID
	ReportSeq uint64
}

// AppendQuery appends the wire form of q to dst.
func AppendQuery(dst []byte, q *QueryBody) []byte {
	dst = append(dst, q.AgentBoot[:]...)
	dst = binary.BigEndian.AppendUint64(dst, q.AgentSeq)
	return append(dst, q.CtrlPub[:]...)
}

// ParseQuery decodes a Query body.
func ParseQuery(body []byte, q *QueryBody) error {
	if len(body) != QueryBodySize {
		return ErrBody
	}
	copy(q.AgentBoot[:], body[0:8])
	q.AgentSeq = binary.BigEndian.Uint64(body[8:16])
	copy(q.CtrlPub[:], body[16:])
	return nil
}

// AppendAck appends the wire form of a to dst.
func AppendAck(dst []byte, a *AckBody) []byte {
	dst = append(dst, a.AgentBoot[:]...)
	return binary.BigEndian.AppendUint64(dst, a.ReportSeq)
}

// ParseAck decodes an Ack body.
func ParseAck(body []byte, a *AckBody) error {
	if len(body) != AckBodySize {
		return ErrBody
	}
	copy(a.AgentBoot[:], body[0:8])
	a.ReportSeq = binary.BigEndian.Uint64(body[8:16])
	return nil
}
