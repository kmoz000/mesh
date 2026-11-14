// Package agent implements the WantasticMesh agent role: it answers a
// controller's authenticated query with a bounded report of its locally
// observed links, keeps a last-known-good neighbor view, and keeps serving
// when the controller is unreachable. It performs no I/O; the caller wires it
// to a transport. It is not safe for concurrent use.
//
// Link inference here is a documented approximation: the current neighbor
// source is the IEEE 1905 topology observer, which sees advertised AL MACs,
// not verified bidirectional radio links. Reports therefore carry low
// confidence until real per-radio telemetry (nl80211/vendor) is wired in.
package agent

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"io"
	"time"

	"wantasticmesh/internal/wmproto"
)

var (
	// ErrIdentity is returned for an empty self or controller id, or network.
	ErrIdentity = errors.New("agent: empty identity")
	// ErrNotForUs is returned when an inbound datagram is not from the
	// configured controller.
	ErrNotForUs = errors.New("agent: datagram not from controller")
)

// EchoWindow is how far behind the agent's current sequence a Query's echoed
// sequence may be. The agent sends at least one message per tick, so this
// bounds how old a held-back Query can be and still be answered.
const EchoWindow = 64

// NeighborSource yields the agent's currently observed neighbor links. It fills
// dst (bounded by the caller to wmproto.MaxLinks) and returns the count. It must
// not allocate and must be cheap; it is called once per report.
type NeighborSource interface {
	Links(dst []wmproto.LinkRecord, now time.Time) int
}

// RadioSource yields the agent's radio records, or 0 when no radio telemetry is
// available yet. Returning 0 is honest: the daemon makes no radio claims until
// a verified telemetry adapter exists.
type RadioSource interface {
	Radios(dst []wmproto.RadioRecord, now time.Time) int
}

// PositionSource yields the agent's current GPS position record. ok is false
// when GPS reporting is disabled (no record is sent); when enabled it returns a
// record each report, with PositionValid set only on an actual fix, so the
// controller distinguishes "no GPS" from "GPS present, no lock".
type PositionSource interface {
	Position(now time.Time) (wmproto.PositionRecord, bool)
}

// Agent holds one agent's identity, codec, and liveness state.
type Agent struct {
	self       wmproto.NodeID
	controller wmproto.NodeID
	network    wmproto.NetworkID
	codec      *wmproto.Codec
	keyID      uint16
	boot       wmproto.BootID
	seq        uint64

	neighbors NeighborSource
	radios    RadioSource
	position  PositionSource

	controllerAlive bool
	lastContact     time.Time

	// Inbound freshness guard for controller-originated Query/Ack. Within the
	// pinned controller boot the sequence must advance. A Query under any other
	// boot is accepted only if it echoes a newer agent sequence than any Query
	// accepted so far, which a recording made before now cannot do.
	ctrlBoot wmproto.BootID
	ctrlSeq  uint64
	haveCtrl bool
	lastEcho uint64

	// Ephemeral X25519 key for this boot, and the controller key the current
	// session was derived against.
	priv     *ecdh.PrivateKey
	pub      [wmproto.PubKeySize]byte
	sessBoot wmproto.BootID
	sessPub  [wmproto.PubKeySize]byte
	haveSess bool

	// The Report awaiting an Ack; an Ack must name exactly this one.
	reportSeq  uint64
	reportChal wmproto.ExchangeID
	haveReport bool
}

// Config carries the agent's identity and shared key with its controller.
type Config struct {
	Network    wmproto.NetworkID
	Self       wmproto.NodeID
	Controller wmproto.NodeID
	KeyID      uint16
	Key        []byte // 32 bytes
	Neighbors  NeighborSource
	Radios     RadioSource    // optional; nil means no radio records
	Position   PositionSource // optional; nil means GPS reporting disabled
	RNG        io.Reader      // nil uses crypto/rand for the boot id and ephemeral key
}

// New builds an agent. It draws a random per-process boot id so a restart is
// distinguishable from a replay and resets the report sequence.
func New(cfg Config) (*Agent, error) {
	if cfg.Network == (wmproto.NetworkID{}) || cfg.Self == (wmproto.NodeID{}) || cfg.Controller == (wmproto.NodeID{}) {
		return nil, ErrIdentity
	}
	if cfg.Neighbors == nil {
		return nil, errors.New("agent: nil neighbor source")
	}
	codec, err := wmproto.NewCodec(cfg.Network, cfg.KeyID, cfg.Key)
	if err != nil {
		return nil, err
	}
	rng := cfg.RNG
	if rng == nil {
		rng = rand.Reader
	}
	var boot wmproto.BootID
	if _, err := io.ReadFull(rng, boot[:]); err != nil {
		return nil, err
	}
	if boot == (wmproto.BootID{}) {
		boot[0] = 1 // boot id must be non-zero
	}
	var seed [wmproto.PubKeySize]byte
	if _, err := io.ReadFull(rng, seed[:]); err != nil {
		return nil, err
	}
	priv, err := ecdh.X25519().NewPrivateKey(seed[:])
	clear(seed[:])
	if err != nil {
		return nil, err
	}
	var pub [wmproto.PubKeySize]byte
	copy(pub[:], priv.PublicKey().Bytes())
	return &Agent{
		priv:       priv,
		pub:        pub,
		self:       cfg.Self,
		controller: cfg.Controller,
		network:    cfg.Network,
		codec:      codec,
		keyID:      cfg.KeyID,
		boot:       boot,
		neighbors:  cfg.Neighbors,
		radios:     cfg.Radios,
		position:   cfg.Position,
	}, nil
}

// Boot returns the agent's boot id for this process.
func (a *Agent) Boot() wmproto.BootID { return a.boot }

// ControllerAlive reports whether the controller has been heard from recently.
func (a *Agent) ControllerAlive() bool { return a.controllerAlive }

// Announce builds an unsolicited announce datagram into dst so the controller
// can learn the agent's address, liveness, and this boot's ephemeral public
// key. It returns the datagram length.
func (a *Agent) Announce(dst []byte, now time.Time) (int, error) {
	a.seq++
	h := wmproto.Header{
		Type:     wmproto.Announce,
		Network:  a.network,
		Sender:   a.self,
		Boot:     a.boot,
		Sequence: a.seq,
		KeyID:    a.keyID,
	}
	return a.codec.Encode(dst, h, a.pub[:])
}

// HandleInbound authenticates one datagram from the controller. On a fresh
// Query it builds and returns a Report datagram into dst; on an Ack for the
// Report it last sent it records controller liveness and returns no datagram.
// out is nil when there is nothing to send. dst must be at least
// wmproto.MaxDatagram bytes and backs out. Any error means the datagram proved
// nothing: the caller must not learn an address or liveness from it.
func (a *Agent) HandleInbound(data, dst []byte, now time.Time) (out []byte, err error) {
	h, body, decErr := a.codec.Decode(data, a.controller)
	if decErr != nil {
		return nil, decErr
	}
	pinned := a.haveCtrl && h.Boot == a.ctrlBoot
	if pinned && h.Sequence <= a.ctrlSeq {
		return nil, wmproto.ErrReplay
	}
	switch h.Type {
	case wmproto.Query:
		var q wmproto.QueryBody
		if err := wmproto.ParseQuery(body, &q); err != nil {
			return nil, err
		}
		// The echo must name this boot and a recent sequence of ours, so the
		// controller has demonstrably heard us since we started.
		if q.AgentBoot != a.boot || q.AgentSeq > a.seq || a.seq-q.AgentSeq > EchoWindow {
			return nil, wmproto.ErrStale
		}
		if !pinned && q.AgentSeq <= a.lastEcho {
			return nil, wmproto.ErrStale
		}
		if !a.haveSess || a.sessBoot != h.Boot || a.sessPub != q.CtrlPub {
			peer, err := ecdh.X25519().NewPublicKey(q.CtrlPub[:])
			if err != nil {
				return nil, wmproto.ErrBody
			}
			shared, err := a.priv.ECDH(peer)
			if err != nil {
				return nil, wmproto.ErrBody
			}
			key := a.codec.DeriveSession(shared, a.boot, h.Boot, &a.pub, &q.CtrlPub)
			clear(shared)
			a.codec.SetSession(key)
			clear(key[:])
			a.sessBoot, a.sessPub, a.haveSess = h.Boot, q.CtrlPub, true
		}
		a.ctrlBoot, a.ctrlSeq, a.haveCtrl = h.Boot, h.Sequence, true
		if q.AgentSeq > a.lastEcho {
			a.lastEcho = q.AgentSeq
		}
		a.controllerAlive = true
		a.lastContact = now
		n, buildErr := a.buildReport(h.Exchange, dst, now)
		if buildErr != nil {
			return nil, buildErr
		}
		return dst[:n], nil
	case wmproto.Ack:
		var ack wmproto.AckBody
		if err := wmproto.ParseAck(body, &ack); err != nil {
			return nil, err
		}
		if !pinned || !a.haveReport || ack.AgentBoot != a.boot ||
			ack.ReportSeq != a.reportSeq || h.Exchange != a.reportChal {
			return nil, wmproto.ErrStale
		}
		a.ctrlSeq = h.Sequence
		a.haveReport = false
		a.controllerAlive = true
		a.lastContact = now
		return nil, nil
	default:
		return nil, wmproto.ErrType
	}
}

// buildReport fills a bounded ReportBody from the neighbor and radio sources and
// encodes a Report echoing the controller's challenge. v0 always sends the full
// bounded set (CompleteRadios|CompleteLinks); deltas are a later optimization,
// so a report sent when the controller returns is already a full snapshot.
func (a *Agent) buildReport(challenge wmproto.ExchangeID, dst []byte, now time.Time) (int, error) {
	var rb wmproto.ReportBody
	rb.NumLinks = a.neighbors.Links(rb.Links[:], now)
	if rb.NumLinks > wmproto.MaxLinks {
		rb.NumLinks = wmproto.MaxLinks
	}
	if a.radios != nil {
		rb.NumRadios = a.radios.Radios(rb.Radios[:], now)
		if rb.NumRadios > wmproto.MaxRadios {
			rb.NumRadios = wmproto.MaxRadios
		}
	}
	if a.position != nil {
		if rec, ok := a.position.Position(now); ok {
			rb.Positions[0] = rec
			rb.NumPositions = 1
		}
	}
	var body [wmproto.MaxBody]byte
	encoded, err := wmproto.AppendReport(body[:0], &rb)
	if err != nil {
		return 0, err
	}
	a.seq++
	h := wmproto.Header{
		Type:         wmproto.Report,
		Flags:        wmproto.CompleteRadios | wmproto.CompleteLinks,
		Network:      a.network,
		Sender:       a.self,
		Boot:         a.boot,
		Exchange:     challenge,
		Sequence:     a.seq,
		LeaseSeconds: wmproto.ReportLease,
		KeyID:        a.keyID,
	}
	n, err := a.codec.Encode(dst, h, encoded)
	if err != nil {
		return 0, err
	}
	a.reportSeq, a.reportChal, a.haveReport = a.seq, challenge, true
	return n, nil
}
