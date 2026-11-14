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
	AckBodySize      = 8 + 8
)

// QueryBody is the decoded body of a Query.
type QueryBody struct {
	AgentBoot BootID
	AgentSeq  uint64
	CtrlPub   [PubKeySize]byte
}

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
