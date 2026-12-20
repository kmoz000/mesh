// Package wmproto implements the bounded, authenticated-and-encrypted
// WantasticMesh v1 wire format and its controller-side exchange state. It
// performs no I/O. The format is private to WantasticMesh; it is not IEEE
// 1905 or EasyMesh. A datagram is a 72-byte cleartext header (used as AEAD
// additional data so routing/identity fields are authenticated) followed by
// the AES-256-GCM encryption of the body and its 16-byte tag.
//
// Two key schedules protect a datagram, both rooted in the per-agent control
// key. Announce and Query, which only carry handshake material, are sealed
// under a static subkey. Report and Ack, which carry telemetry and liveness,
// are sealed under a session subkey that additionally mixes in an ephemeral
// X25519 secret (see DeriveSession), so a control key that leaks later does
// not open reports recorded earlier.
package wmproto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
)

const (
	// Version is the wire version this build speaks. MinVersion is the oldest
	// it accepts. Every header also advertises the sender's highest supported
	// version, so two peers can move to a newer format once both announce it
	// instead of needing a flag day. v0 is refused: it had no handshake
	// freshness and no session keys.
	Version     = 2 // default outbound wire version; preserves v2 bytes
	MaxVersion  = 3 // highest version this build can explicitly encode/decode
	MinVersion  = 1
	HeaderSize  = 72
	TagSize     = 16 // AES-GCM tag
	MaxDatagram = 1200
	MaxBody     = MaxDatagram - HeaderSize - TagSize
	KeySize     = 32
	ReportLease = 90

	nonceSize = 12

	// Direction binds a subkey to who originated the message, so the two
	// directions of one key never share a keystream. It is derived from the
	// message type, not stored, so a receiver recomputes it from the header.
	dirAgent      = 0x01 // agent -> controller: Announce, Report
	dirController = 0x02 // controller -> agent: Query, Ack
)

// Domain-separation prefixes for subkey derivation, one per (schedule,
// direction), kept as heap-resident slices so derivation allocates nothing
// for the label. The trailing byte is the direction.
var (
	encLabelAgent      = []byte("WMSH-v1-enc\x01")
	encLabelController = []byte("WMSH-v1-enc\x02")
	sesLabelAgent      = []byte("WMSH-v1-ses\x01")
	sesLabelController = []byte("WMSH-v1-ses\x02")
	sessionLabel       = []byte("WMSH-v1-session")
	bindLabel          = []byte("WMSH-v1-bind")
)

func labelFor(dir byte, session bool) []byte {
	switch {
	case session && dir == dirController:
		return sesLabelController
	case session:
		return sesLabelAgent
	case dir == dirController:
		return encLabelController
	default:
		return encLabelAgent
	}
}

type NetworkID [8]byte
type NodeID [16]byte
type BootID [8]byte
type ExchangeID [16]byte

type MessageType uint8

const (
	Announce MessageType = 1
	Query    MessageType = 2
	Report   MessageType = 3
	Ack      MessageType = 4
)

const (
	CompleteRadios uint16 = 1 << 0
	CompleteLinks  uint16 = 1 << 1
	Urgent         uint16 = 1 << 2
	// Probe marks a Query sent to a boot the controller has not verified. Its
	// challenge is a cookie: the answer is the agent's next Announce, which
	// echoes it, and no Report is wanted.
	Probe uint16 = 1 << 3
)

var (
	ErrKey       = errors.New("wmproto: key must be 32 bytes")
	ErrIdentity  = errors.New("wmproto: wrong or empty identity")
	ErrLength    = errors.New("wmproto: invalid length")
	ErrHeader    = errors.New("wmproto: invalid header")
	ErrVersion   = errors.New("wmproto: unsupported wire version")
	ErrType      = errors.New("wmproto: unsupported message type")
	ErrFlags     = errors.New("wmproto: invalid flags")
	ErrAuth      = errors.New("wmproto: authentication failed")
	ErrBody      = errors.New("wmproto: invalid message body")
	ErrCapacity  = errors.New("wmproto: capacity exceeded")
	ErrChallenge = errors.New("wmproto: invalid or expired challenge")
	ErrReplay    = errors.New("wmproto: duplicate or replayed message")
	ErrStale     = errors.New("wmproto: handshake does not prove freshness")
	ErrSequence  = errors.New("wmproto: outbound sequence must increase")
	ErrSession   = errors.New("wmproto: no session key established")
	ErrClock     = errors.New("wmproto: clock moved backwards")
)

// Header is the decoded header. The codec checks Network and KeyID against
// its configured values, and Decode additionally pins the expected sender.
// Sequence is scoped to Sender and Boot and, for nonce safety under GCM, must
// strictly increase across every message a node sends under one boot (Announce
// and Report for an agent; Query and Ack for a controller). Exchange is a fresh
// controller-issued challenge for query, report, and ack; an announce uses the
// zero value. MaxVersion is the sender's advertised highest wire version; it
// is filled by Decode. Encode stays on v2; EncodeCapableV2 advertises v3 and
// EncodeV3 requires a proven v3-capable peer.
// WireVersion is the version byte of the datagram that carried this header; it
// is filled by Decode and determines how the body is parsed. Encode ignores it
// and writes v2 unless EncodeV3 is explicitly used.
type Header struct {
	Type         MessageType
	Flags        uint16
	Network      NetworkID
	Sender       NodeID
	Boot         BootID
	Exchange     ExchangeID
	Sequence     uint64
	LeaseSeconds uint16
	KeyID        uint16
	MaxVersion   uint8
	WireVersion  uint8
}

// aeadSlot caches one derived AEAD. gen ties a session slot to the session
// key it was derived from, so installing a new session invalidates it.
type aeadSlot struct {
	set    bool
	dir    byte
	sender NodeID
	boot   BootID
	gen    uint32
	aead   cipher.AEAD
	// Outbound only: the last sequence sealed under this key, so the same
	// nonce is never used twice.
	sealed  bool
	lastSeq uint64
}

func (s *aeadSlot) hit(dir byte, sender NodeID, boot BootID, gen uint32) bool {
	return s.set && s.dir == dir && s.sender == sender && s.boot == boot && s.gen == gen
}

// Codec authenticates and encrypts messages for one network and one per-agent
// key. Use a distinct random 32-byte key for each agent, shared only with its
// configured controller; a group key would let any member read or forge
// another's traffic. Each codec encodes one direction and decodes the other,
// and caches one AEAD per (direction of use, schedule), rederiving only when a
// boot id or the session changes. It reuses crypto state and is therefore not
// safe for concurrent use.
type Codec struct {
	network NetworkID
	keyID   uint16
	kdf     hash.Hash // HMAC-SHA256(control key): static subkeys and session keys

	sesKDF hash.Hash // HMAC-SHA256(session key); nil until SetSession
	sesGen uint32

	// index 0: static schedule (Announce/Query); index 1: session (Report/Ack)
	enc [2]aeadSlot
	dec [2]aeadSlot

	subkey [sha256.Size]byte
	nonce  [nonceSize]byte
	// plain holds decrypted output so Decode does not overwrite the caller's
	// datagram and stays idempotent. The returned body aliases it and is valid
	// only until the next Decode on this codec.
	plain [MaxDatagram]byte
}

func NewCodec(network NetworkID, keyID uint16, key []byte) (*Codec, error) {
	if len(key) != KeySize {
		return nil, ErrKey
	}
	if network == (NetworkID{}) {
		return nil, ErrIdentity
	}
	return &Codec{network: network, keyID: keyID, kdf: hmac.New(sha256.New, key)}, nil
}

// KeyID returns the key id this codec was built with.
func (c *Codec) KeyID() uint16 { return c.keyID }

// DeriveSession computes the session key for one (agent boot, controller boot)
// pair from the X25519 shared secret of the two ephemeral public keys carried
// by Announce and Query. The control key is mixed in, so only a holder of that
// key can complete the handshake; the ephemeral secret is mixed in, so the
// control key alone cannot recompute the result once the ephemeral private
// keys are gone. Both boot ids and both public keys are bound to rule out
// reuse across pairs.
func (c *Codec) DeriveSession(shared []byte, agentBoot, ctrlBoot BootID, agentPub, ctrlPub *[PubKeySize]byte) [KeySize]byte {
	var out [KeySize]byte
	c.kdf.Reset()
	c.kdf.Write(sessionLabel)
	c.kdf.Write(shared)
	c.kdf.Write(agentBoot[:])
	c.kdf.Write(ctrlBoot[:])
	c.kdf.Write(agentPub[:])
	c.kdf.Write(ctrlPub[:])
	c.kdf.Sum(out[:0])
	return out
}

// SetSession installs the session key that Report and Ack are sealed under and
// drops any AEAD derived from the previous one. The key is bound to the
// control key once more here, so the session schedule depends on both even if
// a caller supplies a key that did not come from DeriveSession.
func (c *Codec) SetSession(key [KeySize]byte) {
	var bound [sha256.Size]byte
	c.kdf.Reset()
	c.kdf.Write(bindLabel)
	c.kdf.Write(key[:])
	c.kdf.Sum(bound[:0])
	c.sesKDF = hmac.New(sha256.New, bound[:])
	clear(bound[:])
	c.sesGen++
	c.enc[1], c.dec[1] = aeadSlot{}, aeadSlot{}
}

// ClearSession forgets the session key; Report and Ack then fail with ErrSession.
func (c *Codec) ClearSession() {
	c.sesKDF = nil
	c.sesGen++
	c.enc[1], c.dec[1] = aeadSlot{}, aeadSlot{}
}

// HasSession reports whether a session key is installed.
func (c *Codec) HasSession() bool { return c.sesKDF != nil }

func directionOf(t MessageType) byte {
	switch t {
	case Announce, Report:
		return dirAgent
	case Query, Ack:
		return dirController
	default:
		return 0
	}
}

// usesSession reports whether a message type is sealed under the session key.
func usesSession(t MessageType) bool { return t == Report || t == Ack }

// deriveAEAD computes the per-(schedule, direction, sender, boot) AES-256-GCM
// subkey. It allocates (NewCipher/NewGCM) and runs only on a cache miss, so
// the steady-state Encode/Decode path stays allocation-free.
func (c *Codec) deriveAEAD(session bool, dir byte, sender NodeID, boot BootID) (cipher.AEAD, error) {
	kdf := c.kdf
	if session {
		if c.sesKDF == nil {
			return nil, ErrSession
		}
		kdf = c.sesKDF
	}
	kdf.Reset()
	kdf.Write(labelFor(dir, session))
	kdf.Write(sender[:])
	kdf.Write(boot[:])
	kdf.Sum(c.subkey[:0])
	block, err := aes.NewCipher(c.subkey[:KeySize])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func slotIndex(session bool) int {
	if session {
		return 1
	}
	return 0
}

func (c *Codec) encSlotFor(session bool, dir byte, sender NodeID, boot BootID) (*aeadSlot, error) {
	s := &c.enc[slotIndex(session)]
	if s.hit(dir, sender, boot, c.sesGen) {
		return s, nil
	}
	aead, err := c.deriveAEAD(session, dir, sender, boot)
	if err != nil {
		return nil, err
	}
	*s = aeadSlot{set: true, dir: dir, sender: sender, boot: boot, gen: c.sesGen, aead: aead}
	return s, nil
}

// setNonce writes a 12-byte nonce of four zero bytes and the 8-byte sequence.
// Sequence is unique per subkey, so the nonce never repeats under one key.
func (c *Codec) setNonce(seq uint64) {
	c.nonce[0], c.nonce[1], c.nonce[2], c.nonce[3] = 0, 0, 0, 0
	binary.BigEndian.PutUint64(c.nonce[4:12], seq)
}

// Encode writes one authenticated, encrypted datagram to dst and returns the
// number of bytes used. dst may overlap body. On an error, dst is unchanged in
// length (its bytes may be partially written). Caller-generated boot IDs and
// challenges must be unpredictable and non-repeating; the codec does not
// generate randomness. Sequence must strictly increase per boot across all
// message types: Encode refuses a sequence at or below the last one it sealed
// under the same key.
func (c *Codec) Encode(dst []byte, h Header, body []byte) (int, error) {
	return c.encodeVersion(dst, h, body, Version, Version)
}

// EncodeCapableV2 writes the v2 body and advertises v3 capability in the
// authenticated header. Existing v2 peers can decode it without any new body
// parser. A caller must not send a v3 body based on this advertisement alone:
// the peer must first prove its own v3 support in an authenticated datagram.
func (c *Codec) EncodeCapableV2(dst []byte, h Header, body []byte) (int, error) {
	return c.encodeVersion(dst, h, body, Version, MaxVersion)
}

// EncodeV3 is the explicit, fail-closed v3 sender path. peerMaxVersion must
// have come from an authenticated packet for the currently pinned peer boot;
// a caller cannot infer it from a pre-authentication header peek.
func (c *Codec) EncodeV3(dst []byte, h Header, body []byte, peerMaxVersion uint8) (int, error) {
	if peerMaxVersion < MaxVersion {
		return 0, ErrVersion
	}
	return c.encodeVersion(dst, h, body, MaxVersion, MaxVersion)
}

func (c *Codec) encodeVersion(dst []byte, h Header, body []byte, wireVersion, maxVersion uint8) (int, error) {
	if c == nil || c.kdf == nil {
		return 0, ErrKey
	}
	if wireVersion < MinVersion || wireVersion > MaxVersion || maxVersion < wireVersion || maxVersion > MaxVersion {
		return 0, ErrVersion
	}
	if h.Network != c.network || h.KeyID != c.keyID {
		return 0, ErrIdentity
	}
	if err := validateHeader(h, len(body), wireVersion); err != nil {
		return 0, err
	}
	if err := validateBody(h, body, wireVersion); err != nil {
		return 0, err
	}
	dir := directionOf(h.Type)
	if dir == 0 {
		return 0, ErrType
	}
	total := HeaderSize + len(body) + TagSize
	if len(dst) < total {
		return 0, ErrLength
	}
	slot, err := c.encSlotFor(usesSession(h.Type), dir, h.Sender, h.Boot)
	if err != nil {
		return 0, err
	}
	// The nonce is the sequence, so sealing a sequence twice under one key
	// would break GCM. Refuse; a retransmission must resend the same bytes.
	if slot.sealed && h.Sequence <= slot.lastSeq {
		return 0, ErrSequence
	}
	// Copy the body into place first so it survives even when it overlaps the
	// region that becomes the header.
	copy(dst[HeaderSize:HeaderSize+len(body)], body)
	copy(dst[0:4], "WMSH")
	dst[4] = wireVersion
	dst[5] = byte(h.Type)
	binary.BigEndian.PutUint16(dst[6:8], h.Flags)
	copy(dst[8:16], h.Network[:])
	copy(dst[16:32], h.Sender[:])
	copy(dst[32:40], h.Boot[:])
	copy(dst[40:56], h.Exchange[:])
	binary.BigEndian.PutUint64(dst[56:64], h.Sequence)
	binary.BigEndian.PutUint16(dst[64:66], h.LeaseSeconds)
	binary.BigEndian.PutUint16(dst[66:68], uint16(len(body)))
	binary.BigEndian.PutUint16(dst[68:70], h.KeyID)
	dst[70], dst[71] = maxVersion, 0 // authenticated capability; reserved

	c.setNonce(h.Sequence)
	// Seal in place: plaintext[:0] as dst so the ciphertext+tag overwrite the
	// plaintext region with no allocation.
	ct := slot.aead.Seal(dst[HeaderSize:HeaderSize], c.nonce[:], dst[HeaderSize:HeaderSize+len(body)], dst[:HeaderSize])
	slot.sealed, slot.lastSeq = true, h.Sequence
	if len(ct) != len(body)+TagSize {
		return 0, ErrLength
	}
	return total, nil
}

// PeekKeyID reads the unauthenticated key id of a datagram so a receiver that
// holds more than one key for a sender (during rotation) can pick the codec to
// try. Decode then authenticates the choice.
func PeekKeyID(datagram []byte) (uint16, bool) {
	if len(datagram) < HeaderSize+TagSize {
		return 0, false
	}
	return binary.BigEndian.Uint16(datagram[68:70]), true
}

// PeekBoot reads the unauthenticated boot field. Like PeekKeyID it may only
// select which key to try; Decode then authenticates the whole header.
func PeekBoot(datagram []byte) (BootID, bool) {
	var b BootID
	if len(datagram) < HeaderSize+TagSize {
		return b, false
	}
	copy(b[:], datagram[32:40])
	return b, true
}

// Decode authenticates, decrypts, and validates exactly one datagram from
// expectedSender. The returned body aliases the codec's own buffer, not the
// datagram, and is valid only until the next Decode on this codec. Do not
// select a key solely by trusting the unauthenticated sender field.
func (c *Codec) Decode(datagram []byte, expectedSender NodeID) (Header, []byte, error) {
	var h Header
	if c == nil || c.kdf == nil {
		return h, nil, ErrKey
	}
	if expectedSender == (NodeID{}) {
		return h, nil, ErrIdentity
	}
	if len(datagram) < HeaderSize+TagSize || len(datagram) > MaxDatagram {
		return h, nil, ErrLength
	}
	bodyLen := int(binary.BigEndian.Uint16(datagram[66:68]))
	if bodyLen > MaxBody || len(datagram) != HeaderSize+bodyLen+TagSize {
		return h, nil, ErrLength
	}
	if string(datagram[:4]) != "WMSH" || datagram[71] != 0 {
		return h, nil, ErrHeader
	}
	if datagram[4] < MinVersion || datagram[4] > MaxVersion || datagram[70] < datagram[4] {
		return h, nil, ErrVersion
	}
	h.WireVersion = datagram[4]
	h.Type = MessageType(datagram[5])
	h.Flags = binary.BigEndian.Uint16(datagram[6:8])
	copy(h.Network[:], datagram[8:16])
	copy(h.Sender[:], datagram[16:32])
	copy(h.Boot[:], datagram[32:40])
	copy(h.Exchange[:], datagram[40:56])
	h.Sequence = binary.BigEndian.Uint64(datagram[56:64])
	h.LeaseSeconds = binary.BigEndian.Uint16(datagram[64:66])
	h.KeyID = binary.BigEndian.Uint16(datagram[68:70])
	h.MaxVersion = datagram[70]
	if h.Network != c.network || h.Sender != expectedSender || h.KeyID != c.keyID {
		return Header{}, nil, ErrIdentity
	}
	dir := directionOf(h.Type)
	if dir == 0 {
		return Header{}, nil, ErrType
	}
	// A cache miss derives into a local. The slot is only replaced once the tag
	// verifies, so forged datagrams with made-up boot ids cannot evict the
	// genuine peer's cached key.
	session := usesSession(h.Type)
	slot := &c.dec[slotIndex(session)]
	aead, miss := slot.aead, false
	if !slot.hit(dir, h.Sender, h.Boot, c.sesGen) {
		var err error
		if aead, err = c.deriveAEAD(session, dir, h.Sender, h.Boot); err != nil {
			return Header{}, nil, err
		}
		miss = true
	}
	c.setNonce(h.Sequence)
	// Open into the codec's own buffer, not over the input: Decode must leave
	// the caller's datagram intact (callers redeliver it, and the daemon reads
	// into a shared buffer). The 72-byte header is the AAD, so tampering with
	// any identity/routing field fails authentication.
	pt, err := aead.Open(c.plain[:0], c.nonce[:], datagram[HeaderSize:HeaderSize+bodyLen+TagSize], datagram[:HeaderSize])
	if err != nil {
		return Header{}, nil, ErrAuth
	}
	if miss {
		*slot = aeadSlot{set: true, dir: dir, sender: h.Sender, boot: h.Boot, gen: c.sesGen, aead: aead}
	}
	if err := validateHeader(h, bodyLen, h.WireVersion); err != nil {
		return Header{}, nil, err
	}
	if err := validateBody(h, pt, h.WireVersion); err != nil {
		return Header{}, nil, err
	}
	return h, pt, nil
}

func validateHeader(h Header, bodyLen int, wireVersion uint8) error {
	if bodyLen < 0 || bodyLen > MaxBody {
		return ErrLength
	}
	if h.Network == (NetworkID{}) || h.Sender == (NodeID{}) || h.Boot == (BootID{}) {
		return ErrIdentity
	}
	switch h.Type {
	case Announce:
		if h.Flags & ^Urgent != 0 {
			return ErrFlags
		}
		// Exchange echoes the newest challenge the agent has answered, or is
		// zero before its first Query: it is what dates an Announce.
		if h.LeaseSeconds != 0 || bodyLen != AnnounceBodySize {
			return ErrHeader
		}
	case Query:
		if h.Flags & ^Probe != 0 {
			return ErrFlags
		}
		querySize := QueryBodySize
		if wireVersion >= 3 {
			querySize = QueryBodySizeV3
		}
		if h.Exchange == (ExchangeID{}) || h.LeaseSeconds != 0 || bodyLen != querySize {
			return ErrHeader
		}
	case Ack:
		if h.Flags != 0 {
			return ErrFlags
		}
		ackSize := AckBodySize
		if wireVersion >= 3 {
			ackSize = AckBodySizeV3
		}
		if h.Exchange == (ExchangeID{}) || h.LeaseSeconds != 0 ||
			(bodyLen != ackSize && !(wireVersion >= 3 && bodyLen == AckBodySizeV3Route)) {
			return ErrHeader
		}
	case Report:
		if h.Flags & ^(CompleteRadios|CompleteLinks) != 0 {
			return ErrFlags
		}
		if h.Exchange == (ExchangeID{}) || h.LeaseSeconds != ReportLease {
			return ErrHeader
		}
	default:
		return ErrType
	}
	return nil
}
