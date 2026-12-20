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

	"wantasticmesh/internal/pathtelemetry"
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

// PathTelemetrySource returns a cached, bounded snapshot. Implementations must
// not read sockets, scan, or block in the Report hot path. A false result omits
// extras; candidate observations remain advisory, never verified ownership.
type PathTelemetrySource interface {
	Snapshot(now time.Time) (pathtelemetry.Extras, bool)
}

// ParentProofRequestSource accepts one authenticated v3 Query request without
// socket I/O in the packet loop. Its worker must start a fresh owned-AP read
// after QueueParentProof returns and tag only that result with the exchange.
type ParentProofRequestSource interface {
	QueueParentProof(challenge [16]byte, bssid, station [6]byte) bool
}

// PathTrialExecutor accepts one authenticated directive without doing socket
// I/O in the packet loop. Queue must be bounded and nonblocking; its worker
// owns the local rollback deadline and retains terminal outcome until replaced.
type PathTrialExecutor interface {
	Queue(wmproto.PathDirective) bool
	Snapshot() PathTrialSnapshot
}

// RouteTransactionExecutor is an optional nonblocking, independently guarded
// worker. The production daemon does not supply one. Its Snapshot must be
// based on exact route/firewall readback, not merely queued work.
type RouteTransactionExecutor interface {
	Queue(wmproto.RouteDirective) bool
	Snapshot() pathtelemetry.RouteOutcome
	ControllerEpochChanged()
}

type PathTrialSnapshot struct {
	Outcome   wmproto.PathOutcome
	Active    bool
	Readiness pathtelemetry.TrialReadiness
}

// Agent holds one agent's identity, codec, and liveness state.
type Agent struct {
	serviceProof func(time.Time) pathtelemetry.ServicePath
	self         wmproto.NodeID
	controller   wmproto.NodeID
	network      wmproto.NetworkID
	codec        *wmproto.Codec
	keyID        uint16
	boot         wmproto.BootID
	seq          uint64

	neighbors      NeighborSource
	radios         RadioSource
	position       PositionSource
	pathTelemetry  PathTelemetrySource
	pathTrial      PathTrialExecutor
	routeTxn       RouteTransactionExecutor
	directiveGate  wmproto.DirectiveGate
	pathOutcome    wmproto.PathOutcome
	ackedOutcomeID uint64
	pathActive     bool
	pathReadiness  pathtelemetry.TrialReadiness
	routeGate      wmproto.RouteGate
	routeOutcome   pathtelemetry.RouteOutcome
	reportRoute    pathtelemetry.ClientRoute
	protocolV3     bool // explicit opt-in; default runtime remains v2
	peerMaxVersion uint8
	peerCapBoot    wmproto.BootID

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

	// The newest controller challenge this agent has answered. Every Announce
	// echoes it, which lets the controller date the Announce by its own clock.
	lastChal wmproto.ExchangeID

	// The Report awaiting an Ack; an Ack must name exactly this one.
	reportSeq     uint64
	reportOutcome wmproto.PathOutcome
	reportAt      time.Time
	reannounced   bool // an Announce has gone out since the unacknowledged Report

	urgent    bool   // announce now: a controller that has not verified this boot is waiting for its cookie
	urgentAnn uint16 // flags OR'd into the next Announce header (e.g. wmproto.Urgent on link-state change)

	// Until the controller sends this boot a normal Query it has not
	// verified us, and each lost Announce, probe or echo would otherwise cost
	// a full announce interval. So the first few Announces of an unverified
	// boot go out at FastAnnounce spacing.
	verified   bool
	fast       uint8
	lastAnnAt  time.Time
	probeChal  wmproto.ExchangeID // the cookie last echoed
	haveProbe  bool
	reportChal wmproto.ExchangeID
	haveReport bool
}

// Config carries the agent's identity and shared key with its controller.
type Config struct {
	ServiceProof  func(time.Time) pathtelemetry.ServicePath
	Network       wmproto.NetworkID
	Self          wmproto.NodeID
	Controller    wmproto.NodeID
	KeyID         uint16
	Key           []byte // 32 bytes
	Neighbors     NeighborSource
	Radios        RadioSource              // optional; nil means no radio records
	Position      PositionSource           // optional; nil means GPS reporting disabled
	PathTelemetry PathTelemetrySource      // optional cached v3 AP/candidate telemetry
	PathTrial     PathTrialExecutor        // optional nonblocking v3 transaction worker
	RouteTxn      RouteTransactionExecutor // optional; no production implementation wired
	ProtocolV3    bool                     // opt-in for v3 negotiation; no path actuation
	RNG           io.Reader                // nil uses crypto/rand for the boot id and ephemeral key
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
		priv:          priv,
		pub:           pub,
		self:          cfg.Self,
		controller:    cfg.Controller,
		network:       cfg.Network,
		codec:         codec,
		keyID:         cfg.KeyID,
		boot:          boot,
		neighbors:     cfg.Neighbors,
		radios:        cfg.Radios,
		position:      cfg.Position,
		pathTelemetry: cfg.PathTelemetry, serviceProof: cfg.ServiceProof,
		pathTrial:  cfg.PathTrial,
		routeTxn:   cfg.RouteTxn,
		protocolV3: cfg.ProtocolV3,
	}, nil
}

// Boot returns the agent's boot id for this process.
func (a *Agent) Boot() wmproto.BootID { return a.boot }

// ControllerAlive reports whether the controller has been heard from recently.
func (a *Agent) ControllerAlive() bool { return a.controllerAlive }

// FastAnnounce is the Announce spacing of a boot the controller has not yet
// verified, and FastAnnounces how many go out at that spacing before the
// regular cadence takes over.
const (
	FastAnnounce  = 500 * time.Millisecond
	FastAnnounces = 8
)

// AckWait is how long an agent waits for the Ack of a Report before it assumes
// the Report or the Ack was lost.
const AckWait = 400 * time.Millisecond

// AnnounceDue reports whether an Announce should go out ahead of the regular
// cadence: the last Report has gone unacknowledged for AckWait and nothing has
// been announced since. That Announce echoes the challenge the lost Report
// answered, so the controller gets its proof of life one datagram later
// instead of one exchange later. It asks for at most one extra Announce per
// Report, and none at all when nothing is being lost.
//
// It is also true straight after a probe: a controller that has not verified
// this boot is waiting for its cookie to come back in an Announce.
//
// And it is true every FastAnnounce, up to FastAnnounces times, while the
// controller has not verified this boot.
func (a *Agent) AnnounceDue(now time.Time) bool {
	if a.urgent || a.haveReport && !a.reannounced && now.Sub(a.reportAt) >= AckWait {
		return true
	}
	return !a.verified && a.fast < FastAnnounces && now.Sub(a.lastAnnAt) >= FastAnnounce
}

// MarkUrgent sets flags on the next Announce and makes it due immediately.
func (a *Agent) MarkUrgent(flags uint16) {
	a.urgentAnn |= flags
	a.urgent = true
}

// Announce builds an unsolicited announce datagram into dst so the controller
// can learn the agent's address, liveness, and this boot's ephemeral public
// key. It returns the datagram length.
func (a *Agent) Announce(dst []byte, now time.Time) (int, error) {
	a.reannounced, a.urgent = true, false
	if !a.verified && a.fast < FastAnnounces && !a.lastAnnAt.IsZero() {
		a.fast++
	}
	a.lastAnnAt = now
	a.seq++
	h := wmproto.Header{
		Type:     wmproto.Announce,
		Network:  a.network,
		Sender:   a.self,
		Boot:     a.boot,
		Exchange: a.lastChal,
		Sequence: a.seq,
		KeyID:    a.keyID,
		Flags:    a.urgentAnn,
	}
	a.urgentAnn = 0
	if a.protocolV3 {
		return a.codec.EncodeCapableV2(dst, h, a.pub[:])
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
	if h.WireVersion > wmproto.Version && !a.protocolV3 {
		return nil, wmproto.ErrVersion
	}
	pinned := a.haveCtrl && h.Boot == a.ctrlBoot
	if pinned && h.Sequence <= a.ctrlSeq {
		return nil, wmproto.ErrReplay
	}
	switch h.Type {
	case wmproto.Query:
		var q wmproto.QueryBody
		var qv3 wmproto.QueryBodyV3
		if h.WireVersion >= 3 {
			if err := wmproto.ParseQueryV3(body, &qv3); err != nil {
				return nil, err
			}
			q = qv3.QueryBody
		} else {
			if err := wmproto.ParseQuery(body, &q); err != nil {
				return nil, err
			}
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
		if a.haveCtrl && a.ctrlBoot != h.Boot {
			if resetter, ok := a.pathTrial.(interface{ ControllerEpochChanged() }); ok {
				resetter.ControllerEpochChanged()
			}
			a.directiveGate = wmproto.DirectiveGate{}
			a.pathOutcome = wmproto.PathOutcome{}
			a.ackedOutcomeID = 0
			a.pathActive = false
			a.pathReadiness = pathtelemetry.TrialReadiness{}
			a.routeGate = wmproto.RouteGate{}
			a.routeOutcome = pathtelemetry.RouteOutcome{}
			a.reportRoute = pathtelemetry.ClientRoute{}
			if a.routeTxn != nil {
				a.routeTxn.ControllerEpochChanged()
			}
		}
		a.ctrlBoot, a.ctrlSeq, a.haveCtrl = h.Boot, h.Sequence, true
		a.peerCapBoot, a.peerMaxVersion = h.Boot, h.MaxVersion
		if q.AgentSeq > a.lastEcho {
			a.lastEcho = q.AgentSeq
		}
		a.controllerAlive = true
		a.lastContact = now
		a.lastChal = h.Exchange
		if h.Flags&wmproto.Probe != 0 {
			// Not a request for telemetry: the controller cannot open a
			// Report from a boot it has not verified. Echo the cookie, once
			// per cookie: several copies of one Announce draw several probes
			// carrying the same one.
			if !a.haveProbe || a.probeChal != h.Exchange {
				a.urgent = true
				a.probeChal, a.haveProbe = h.Exchange, true
			}
			if a.verified {
				a.verified, a.fast = false, 0
			}
			return nil, nil
		}
		a.verified = true
		if h.WireVersion >= 3 && qv3.HasParentProof {
			if source, ok := a.pathTelemetry.(ParentProofRequestSource); ok {
				// A missing or busy worker yields no proof; the ordinary Report
				// still answers this Query. No cached sighting is retagged.
				source.QueueParentProof(h.Exchange, qv3.ParentBSSID, qv3.StationMAC)
			}
		}
		n, buildErr := a.buildReport(h.Exchange, dst, now)
		if buildErr != nil {
			return nil, buildErr
		}
		return dst[:n], nil
	case wmproto.Ack:
		var ack wmproto.AckBody
		var v3 wmproto.AckBodyV3
		if h.WireVersion >= 3 {
			if err := wmproto.ParseAckV3(body, &v3); err != nil {
				return nil, err
			}
			ack = v3.AckBody
		} else {
			if err := wmproto.ParseAck(body, &ack); err != nil {
				return nil, err
			}
		}
		if !pinned || !a.haveReport || ack.AgentBoot != a.boot ||
			ack.ReportSeq != a.reportSeq || h.Exchange != a.reportChal {
			return nil, wmproto.ErrStale
		}
		if h.WireVersion >= 3 {
			d, err := a.directiveGate.Accept(h, v3, a.boot, a.reportSeq, a.reportChal)
			if err != nil {
				return nil, err
			}
			// An authenticated Ack for the exact Report proves the controller
			// received its terminal statement. A lost Ack leaves it in place.
			if isTerminalPathOutcome(a.reportOutcome) && a.pathOutcome == a.reportOutcome {
				a.ackedOutcomeID = a.pathOutcome.ID
				a.pathOutcome = wmproto.PathOutcome{}
			}
			if d.ID != 0 {
				a.pathOutcome = wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
				a.pathActive = false
				if a.pathTrial != nil && a.pathTrial.Queue(d) {
					a.pathOutcome.Status = wmproto.PathOutcomeAccepted
					a.pathActive = true
				}
			}
			if v3.HasRouteDirective {
				if v3.RouteDirective.Phase != wmproto.RouteWithdraw {
					if !a.reportRoute.Present {
						return nil, wmproto.ErrStale
					}
					digest, err := pathtelemetry.ClientRouteDigest(a.reportRoute)
					if err != nil || digest != v3.RouteDirective.PlanHash ||
						a.reportRoute.Prefix != v3.RouteDirective.ClientPrefix ||
						a.reportRoute.Gateway != v3.RouteDirective.ClientGateway ||
						a.reportRoute.DHCPGeneration != v3.RouteDirective.DHCPGeneration ||
						a.reportRoute.LeaseGeneration != v3.RouteDirective.LeaseGeneration {
						return nil, wmproto.ErrStale
					}
				}
				rd, err := a.routeGate.Accept(h, v3, a.boot, a.reportSeq, a.reportChal)
				if err != nil {
					return nil, err
				}
				if a.routeTxn == nil || !a.routeTxn.Queue(rd) {
					// The installed daemon supplies no executor: it reports a
					// terminal rejection and never touches Linux networking.
					a.routeOutcome = pathtelemetry.RouteOutcome{Present: true, ID: rd.ID,
						Phase: uint8(rd.Phase), Status: pathtelemetry.RouteRejected,
						PlanHash: rd.PlanHash, DHCPGeneration: rd.DHCPGeneration,
						LeaseGeneration: rd.LeaseGeneration}
				}
			}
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
	useV3 := a.protocolV3 && a.peerMaxVersion >= wmproto.MaxVersion && a.peerCapBoot == a.ctrlBoot
	var encoded []byte
	var err error
	if useV3 {
		a.refreshPathTrial()
		rb.Outcome = a.pathOutcome
		var extras pathtelemetry.Extras
		if a.pathTelemetry != nil {
			if snapshot, ok := a.pathTelemetry.Snapshot(now); ok {
				extras = snapshot
			}
		}
		extras.ServicePath = pathtelemetry.ServicePath{} // Only the dedicated post-move observer produces this claim.
		if a.serviceProof != nil {
			extras.ServicePath = a.serviceProof(now)
		}
		extras.DirectiveState = pathtelemetry.DirectiveState{Present: true,
			HighestAcceptedID: a.directiveGate.LastID, TrialActive: a.pathActive}
		extras.TrialReadiness = a.pathReadiness
		if a.routeTxn != nil {
			if snapshot := a.routeTxn.Snapshot(); snapshot.Present {
				a.routeOutcome = snapshot
			}
		}
		extras.RouteOutcome = a.routeOutcome
		var raw [pathtelemetry.MaxBytes]byte
		var encodedExtras []byte
		for {
			var e error
			encodedExtras, e = pathtelemetry.Append(raw[:0], extras)
			if e != pathtelemetry.ErrCapacity {
				if e != nil {
					return 0, e
				}
				break
			}
			// Preserve owned AP identity and directive state before the
			// advisory scan-cache tail when the fixed v3 budget fills.
			if extras.ServicePath.Generation != 0 {
				extras.ServicePath = pathtelemetry.ServicePath{}
			} else if extras.NumCandidates > 0 {
				extras.NumCandidates--
			} else if extras.NumParentStations > 0 {
				extras.NumParentStations--
			} else if extras.ParentProof.Present {
				extras.ParentProof = pathtelemetry.ParentProof{}
			} else if extras.NumAPBSS > 0 {
				extras.NumAPBSS--
			} else {
				return 0, e
			}
		}
		copy(rb.Extras[:], encodedExtras)
		rb.NumExtras = len(encodedExtras)
		a.reportRoute = extras.ClientRoute
		encoded, err = wmproto.AppendReportV3(body[:0], &rb)
	} else {
		encoded, err = wmproto.AppendReport(body[:0], &rb)
	}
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
	var n int
	if useV3 {
		n, err = a.codec.EncodeV3(dst, h, encoded, a.peerMaxVersion)
	} else {
		n, err = a.codec.Encode(dst, h, encoded)
	}
	if err != nil {
		return 0, err
	}
	a.reportSeq, a.reportChal, a.haveReport = a.seq, challenge, true
	a.reportOutcome = rb.Outcome
	a.reportAt, a.reannounced = now, false
	return n, nil
}

func (a *Agent) refreshPathTrial() {
	if a.pathTrial == nil {
		return
	}
	s := a.pathTrial.Snapshot()
	a.pathReadiness = s.Readiness
	if s.Outcome.ID == a.directiveGate.LastID && s.Outcome.ID != 0 &&
		s.Outcome.ID != a.ackedOutcomeID {
		switch s.Outcome.Status {
		case wmproto.PathOutcomeAccepted:
			if s.Active {
				a.pathOutcome, a.pathActive = s.Outcome, true
			}
		case wmproto.PathOutcomeApplied, wmproto.PathOutcomeRolledBack, wmproto.PathOutcomeRejected:
			if !s.Active {
				a.pathOutcome, a.pathActive = s.Outcome, false
			}
		}
	} else {
		// A controller reboot does not cancel an already running local
		// trial. Clear the active bit once that old local trial terminates.
		a.pathActive = s.Active
	}
}

func isTerminalPathOutcome(o wmproto.PathOutcome) bool {
	switch o.Status {
	case wmproto.PathOutcomeApplied, wmproto.PathOutcomeRolledBack, wmproto.PathOutcomeRejected:
		return o.ID != 0
	}
	return false
}
