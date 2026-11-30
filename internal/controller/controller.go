// Package controller implements the WantasticMesh controller role: it issues
// authenticated query challenges to its configured agents, accepts their
// reports through wmproto's replay-protected exchange state, and assembles a
// bounded last-known-good adjacency view. It performs no I/O; the caller wires
// it to a transport. It is not safe for concurrent use (it reuses crypto state
// per agent codec and a single exchange table).
package controller

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// MaxAgents bounds both the configured-agent list and the node view.
const MaxAgents = wmproto.MaxAgents

// MaxKeysPerAgent is how many control keys one agent may have configured at
// once. Two is what rotation needs: the outgoing key and its replacement.
const MaxKeysPerAgent = 2

// DefaultStaleTTL is how long a node may be silent before it is flagged stale.
// The entry is kept (for recovery), not dropped. Agents announce every 2 s and
// lost Queries are retried within half a second, so 30 s is fifteen missed
// announces in a row: quick to notice a dead node, far beyond what loss alone
// produces.
const DefaultStaleTTL = 30 * time.Second

var (
	// ErrCapacity is returned when more than MaxAgents agents are configured.
	ErrCapacity = errors.New("controller: agent capacity exceeded")
	// ErrDuplicate is returned when the same agent id is configured twice.
	ErrDuplicate = errors.New("controller: duplicate agent id")
	// ErrUnknownAgent is returned by BuildQuery for an id that is not configured.
	ErrUnknownAgent = errors.New("controller: unknown agent id")
	// ErrIdentity is returned for an empty self id or network.
	ErrIdentity = errors.New("controller: empty identity")
	// ErrNoContact is returned by BuildQuery when the agent has not announced
	// itself yet, so there is no boot to address and no key to agree on.
	ErrNoContact = errors.New("controller: agent has not announced")
)

type agentKey struct {
	used  bool
	keyID uint16
	codec *wmproto.Codec
}

// agentCfg is one configured agent: its key(s) and the handshake material for
// the boot the controller has verified (pinned). Nothing is kept for boots
// that have not proved themselves.
type agentCfg struct {
	used   bool
	id     wmproto.NodeID
	keys   [MaxKeysPerAgent]agentKey
	outSeq uint64 // controller's own monotonic sequence for Query/Ack to this agent

	havePinned bool
	pinnedBoot wmproto.BootID
	pinnedPub  [wmproto.PubKeySize]byte
	pinnedKey  int // index into keys the agent last proved it holds

	// What the installed session key was derived against.
	haveSess            bool
	sessKey             int
	sessBoot            wmproto.BootID
	sessPub             [wmproto.PubKeySize]byte
	pathTrial           pathTrialState
	lastPathDirectiveID uint64
	routeTxn            routeTxnState
	lastRouteID         uint64
}

func (a *agentCfg) keyIndex(keyID uint16) int {
	for i := range a.keys {
		if a.keys[i].used && a.keys[i].keyID == keyID {
			return i
		}
	}
	return -1
}

// Node is a decoded, read-only view of one agent's latest accepted report.
type Node struct {
	ID               wmproto.NodeID
	Boot             wmproto.BootID
	Sequence         uint64
	Radios           [wmproto.MaxRadios]wmproto.RadioRecord
	NumRadios        int
	Links            [wmproto.MaxLinks]wmproto.LinkRecord
	NumLinks         int
	Position         wmproto.PositionRecord
	HasPosition      bool
	PathTelemetry    pathtelemetry.Extras // authenticated v3 Report; cached candidates remain advisory
	HasPathTelemetry bool
	PathOutcome      wmproto.PathOutcome       // authenticated v3 outcome; not independent forwarding proof
	ClientRouteClaim pathtelemetry.ClientRoute // retained DHCP/prefix claim; absence is not release
	LastSeen         time.Time                 // newest moment the node is proven to have been alive
	LastReport       time.Time                 // the same for the newest accepted Report: the age of the telemetry above
	Stale            bool
	// TelemetryStale: the node is alive, but no Report has been accepted from
	// it within the stale TTL, so Radios, Links and Position are old.
	TelemetryStale bool
	Reports        uint64 // Reports accepted from this node since it was first seen
}

type nodeRecord struct {
	used bool
	Node
}

// Controller holds configured agents and the assembled view.
type Controller struct {
	servicePath *servicePathGate
	self        wmproto.NodeID
	network     wmproto.NetworkID
	boot        wmproto.BootID
	priv        *ecdh.PrivateKey // ephemeral for this run; gone at exit
	pub         [wmproto.PubKeySize]byte
	rng         io.Reader
	staleTTL    time.Duration
	changes     uint64 // bumped whenever a node joins, restarts, or flips stale

	cookieKey [32]byte  // secret for probe cookies; gone at exit
	started   time.Time // origin of the cookie clock, set on first use

	ex              wmproto.Controller
	agents          [MaxAgents]agentCfg
	nAgents         int
	nodes           [MaxAgents]nodeRecord
	protocolV3      bool // explicit opt-in; default runtime remains v2
	pathDirectives  bool // separate opt-in, never enabled by the current runtime
	routeDirectives bool // separate opt-in; current daemon never enables this
	claimStore      ClaimStore
	claims          ClaimSnapshot
}

// EnableProtocolV3 opts this controller into v3 capability advertisement and
// no-directive v3 Ack exchange. It does not enable path actuation.
func (c *Controller) EnableProtocolV3() { c.protocolV3 = true }

// New builds a controller for one network with the given self id. rng supplies
// unpredictable challenge bytes; pass nil to use crypto/rand.
func New(network wmproto.NetworkID, self wmproto.NodeID, rng io.Reader) (*Controller, error) {
	if network == (wmproto.NetworkID{}) || self == (wmproto.NodeID{}) {
		return nil, ErrIdentity
	}
	if rng == nil {
		rng = rand.Reader
	}
	// A fresh random boot id per run is required for GCM nonce safety: the
	// controller's Query/Ack subkey is bound to (direction, self, boot), so a
	// restart must change boot or a reset sequence counter would reuse a nonce.
	var boot wmproto.BootID
	if _, err := io.ReadFull(rng, boot[:]); err != nil {
		return nil, err
	}
	if boot == (wmproto.BootID{}) {
		boot[0] = 1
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
	c := &Controller{self: self, network: network, boot: boot, priv: priv, rng: rng, staleTTL: DefaultStaleTTL}
	copy(c.pub[:], priv.PublicKey().Bytes())
	if _, err := io.ReadFull(rng, c.cookieKey[:]); err != nil {
		return nil, err
	}
	return c, nil
}

// SetStaleTTL overrides how long a node is retained before being flagged stale.
func (c *Controller) SetStaleTTL(d time.Duration) {
	if d > 0 {
		c.staleTTL = d
	}
}

// AddAgent registers an agent id and a control key. A distinct random 32-byte
// key per agent is required, as a shared group key would let any member forge
// another's reports. Calling it again for the same id with a different keyID
// adds a second key, which is how a key is rotated: configure the new key
// beside the old one, move the agent to it, then drop the old line. The
// controller answers with whichever key the agent last proved it holds.
func (c *Controller) AddAgent(id wmproto.NodeID, keyID uint16, key []byte) error {
	if id == (wmproto.NodeID{}) {
		return ErrIdentity
	}
	codec, err := wmproto.NewCodec(c.network, keyID, key)
	if err != nil {
		return err
	}
	free := -1
	for i := range c.agents {
		a := &c.agents[i]
		if !a.used {
			if free < 0 {
				free = i
			}
			continue
		}
		if a.id != id {
			continue
		}
		if a.keyIndex(keyID) >= 0 {
			return ErrDuplicate
		}
		for k := range a.keys {
			if !a.keys[k].used {
				a.keys[k] = agentKey{used: true, keyID: keyID, codec: codec}
				return nil
			}
		}
		return ErrCapacity
	}
	if free < 0 {
		return ErrCapacity
	}
	c.agents[free] = agentCfg{used: true, id: id}
	c.agents[free].keys[0] = agentKey{used: true, keyID: keyID, codec: codec}
	c.nAgents++
	return nil
}

func (c *Controller) findAgent(id wmproto.NodeID) *agentCfg {
	for i := range c.agents {
		if c.agents[i].used && c.agents[i].id == id {
			return &c.agents[i]
		}
	}
	return nil
}

// Self returns the controller's node id.
func (c *Controller) Self() wmproto.NodeID { return c.self }

// senderOf reads the unauthenticated sender field. It only selects a candidate
// key; Decode then authenticates that the sender is genuine, so a spoofed field
// merely picks a key that will not verify.
func senderOf(data []byte) (wmproto.NodeID, bool) {
	if len(data) < wmproto.HeaderSize+wmproto.TagSize {
		return wmproto.NodeID{}, false
	}
	var id wmproto.NodeID
	copy(id[:], data[16:32])
	return id, true
}

// HandleInbound authenticates one datagram and says how far to trust it.
// VerdictFresh means it is proven current: the caller may record its source as
// the agent's address. VerdictProbe means it is an unproven boot: the caller
// may send that source a Query but must keep the verified address. VerdictDrop
// means learn nothing. For an accepted Report it also returns an Ack datagram
// to send back to the source; ack is nil otherwise. ackBuf must be at least
// wmproto.MaxDatagram bytes and backs ack.
func (c *Controller) HandleInbound(data, ackBuf []byte, now time.Time) (sender wmproto.NodeID, verdict wmproto.Verdict, ack []byte, err error) {
	claimed, good := senderOf(data)
	if !good {
		return wmproto.NodeID{}, wmproto.VerdictDrop, nil, wmproto.ErrLength
	}
	cfg := c.findAgent(claimed)
	if cfg == nil {
		return wmproto.NodeID{}, wmproto.VerdictDrop, nil, ErrUnknownAgent
	}
	keyID, _ := wmproto.PeekKeyID(data)
	k := cfg.keyIndex(keyID)
	if k < 0 {
		return wmproto.NodeID{}, wmproto.VerdictDrop, nil, ErrUnknownAgent
	}
	h, body, decErr := cfg.keys[k].codec.Decode(data, claimed)
	if decErr != nil {
		return wmproto.NodeID{}, wmproto.VerdictDrop, nil, decErr
	}
	if h.WireVersion > wmproto.Version && !c.protocolV3 {
		return h.Sender, wmproto.VerdictDrop, nil, wmproto.ErrVersion
	}
	switch h.Type {
	case wmproto.Report:
		var pathExtras pathtelemetry.Extras
		if h.WireVersion >= 3 {
			var checked wmproto.ReportBody
			if err := wmproto.ParseReport(body, &checked, h.WireVersion); err != nil {
				return h.Sender, wmproto.VerdictDrop, nil, err
			}
			if err := c.checkPathOutcome(cfg, h, checked.Outcome); err != nil {
				return h.Sender, wmproto.VerdictDrop, nil, err
			}
			if err := pathtelemetry.Parse(checked.Extras[:checked.NumExtras], &pathExtras); err != nil {
				return h.Sender, wmproto.VerdictDrop, nil, err
			}
			if err := c.checkRouteOutcome(cfg, h, pathExtras.RouteOutcome); err != nil {
				return h.Sender, wmproto.VerdictDrop, nil, err
			}
			if c.duplicateAPOwner(h.Sender, &pathExtras, now) {
				return h.Sender, wmproto.VerdictDrop, nil, ErrDuplicate
			}
			if err := c.checkClientRouteClaim(h.Sender, pathExtras.ClientRoute); err != nil {
				return h.Sender, wmproto.VerdictDrop, nil, err
			}
		}
		// The session vouches only for the boot it was derived against.
		if !cfg.havePinned || h.Boot != cfg.pinnedBoot {
			return h.Sender, wmproto.VerdictDrop, nil, wmproto.ErrChallenge
		}
		provenAt, err := c.ex.AcceptReportAt(h, now)
		if err != nil {
			return h.Sender, wmproto.VerdictDrop, nil, err
		}
		cfg.pinnedKey = k
		if err := c.storeReport(h, body, pathExtras, provenAt, now); err != nil {
			return h.Sender, wmproto.VerdictFresh, nil, err
		}
		if c.servicePath != nil {
			c.servicePath.observe(h, pathExtras.ServicePath, provenAt, now)
		}
		if h.WireVersion >= 3 {
			var rb wmproto.ReportBody
			if err := wmproto.ParseReport(body, &rb, h.WireVersion); err == nil {
				c.recordPathOutcome(cfg, rb.Outcome, now)
			}
			c.recordRouteOutcome(cfg, pathExtras.RouteOutcome, now)
		}
		n, ackErr := c.buildAck(cfg, k, h, ackBuf, now)
		if ackErr != nil {
			return h.Sender, wmproto.VerdictFresh, nil, ackErr
		}
		return h.Sender, wmproto.VerdictFresh, ackBuf[:n], nil
	case wmproto.Announce:
		v, provenAt, err := c.ex.ObserveAnnounceAt(h, now)
		switch v {
		case wmproto.VerdictFresh:
			// Same boot, newer sequence, and it names a challenge we issued:
			// the agent was alive when that challenge went out.
			if rec := c.find(h.Sender); rec != nil {
				c.alive(rec, provenAt, now)
			}
		case wmproto.VerdictProbe:
			// An unproven boot. If it echoes a cookie we minted for exactly
			// this boot and public key, that is its proof; pin it. Otherwise
			// answer with a fresh cookie and remember nothing.
			var pub [wmproto.PubKeySize]byte
			copy(pub[:], body)
			if at, ok := c.cookieIssued(h.Exchange, h.Sender, h.Boot, &pub, now); ok {
				if c.ex.Pin(h, at, now) == nil {
					cfg.havePinned, cfg.pinnedBoot, cfg.pinnedKey, cfg.pinnedPub = true, h.Boot, k, pub
					cfg.haveSess = false
					return h.Sender, wmproto.VerdictPinned, nil, nil
				}
			}
			n, perr := c.buildProbe(cfg, k, h, &pub, ackBuf, now)
			if perr != nil {
				return h.Sender, wmproto.VerdictProbe, nil, perr
			}
			return h.Sender, wmproto.VerdictProbe, ackBuf[:n], nil
		}
		// An Announce with the Urgent flag requests an immediate Query so the
		// controller can collect the agent's report without waiting for the
		// next scheduled cadence. This applies to Fresh and Nudge verdicts
		// (the pinned boot is talking); Probe/Pinned already trigger a probe
		// or query at the source, and Repeat adds nothing new.
		if h.Flags&wmproto.Urgent != 0 && (v == wmproto.VerdictFresh || v == wmproto.VerdictNudge) {
			c.ex.RequestQuery(h.Sender)
		}
		return h.Sender, v, nil, err
	default:
		return h.Sender, wmproto.VerdictDrop, nil, wmproto.ErrType
	}
}

// cookieLife is how long a probe cookie may be echoed. It bounds how slow a
// path a restarted agent can be verified over.
const cookieLife = 15 * time.Second

// cookieTimeSize is the width of the issue time carried in a cookie:
// milliseconds since this controller started, 48 bits.
const cookieTimeSize = 6

var cookieLabel = []byte("WMSH-v1-cookie")

// cookie mints the probe challenge for one unproven boot: the issue time, and
// a MAC over it with the agent, boot and public key under a secret that lives
// only in this run. It is the whole of the controller's memory of that boot.
func (c *Controller) cookie(id wmproto.NodeID, boot wmproto.BootID, pub *[wmproto.PubKeySize]byte, ms uint64) wmproto.ExchangeID {
	var out wmproto.ExchangeID
	var t [8]byte
	binary.BigEndian.PutUint64(t[:], ms)
	copy(out[:cookieTimeSize], t[8-cookieTimeSize:])
	m := hmac.New(sha256.New, c.cookieKey[:])
	m.Write(cookieLabel)
	m.Write(id[:])
	m.Write(boot[:])
	m.Write(pub[:])
	m.Write(out[:cookieTimeSize])
	var sum [sha256.Size]byte
	copy(out[cookieTimeSize:], m.Sum(sum[:0]))
	return out
}

// cookieClock maps a time to milliseconds since this controller started. It
// never returns 0, so a cookie is never the zero challenge.
func (c *Controller) cookieClock(now time.Time) uint64 {
	if c.started.IsZero() || now.Before(c.started) {
		c.started = now.Add(-time.Millisecond)
	}
	return uint64(now.Sub(c.started) / time.Millisecond)
}

// cookieIssued verifies an echoed cookie and returns when it was issued.
func (c *Controller) cookieIssued(echo wmproto.ExchangeID, id wmproto.NodeID, boot wmproto.BootID, pub *[wmproto.PubKeySize]byte, now time.Time) (time.Time, bool) {
	var t [8]byte
	copy(t[8-cookieTimeSize:], echo[:cookieTimeSize])
	ms := binary.BigEndian.Uint64(t[:])
	if ms == 0 || ms > c.cookieClock(now) {
		return time.Time{}, false
	}
	at := c.started.Add(time.Duration(ms) * time.Millisecond)
	if now.Sub(at) > cookieLife {
		return time.Time{}, false
	}
	want := c.cookie(id, boot, pub, ms)
	if !hmac.Equal(want[:], echo[:]) {
		return time.Time{}, false
	}
	return at, true
}

// buildProbe encodes a Query to an unproven boot, flagged as a probe, with a
// cookie as its challenge. The agent does not report to it; it announces
// again at once, and the cookie coming back in that Announce is the proof.
func (c *Controller) buildProbe(cfg *agentCfg, k int, ann wmproto.Header, pub *[wmproto.PubKeySize]byte, dst []byte, now time.Time) (int, error) {
	chal := c.cookie(cfg.id, ann.Boot, pub, c.cookieClock(now))
	return c.encodeQuery(cfg, cfg.keys[k].codec, k, wmproto.Probe, ann.Boot, ann.Sequence, chal, dst)
}

func (c *Controller) buildAck(cfg *agentCfg, k int, report wmproto.Header, dst []byte, now time.Time) (int, error) {
	var buf [wmproto.AckBodySizeV3Route]byte
	var body []byte
	if c.protocolV3 && report.WireVersion >= 3 {
		var err error
		ack := wmproto.AckBodyV3{AckBody: wmproto.AckBody{AgentBoot: report.Boot, ReportSeq: report.Sequence}}
		if p := &cfg.pathTrial; c.pathDirectives && p.active && p.outcome == (wmproto.PathOutcome{}) &&
			p.agentBoot == report.Boot && report.Sequence > p.afterSeq &&
			!now.Before(p.queuedAt) && now.Sub(p.queuedAt) <= pathCommandQueueLifetime &&
			c.find(cfg.id).ReadyForPathDirective(p.fromBSSID, p.directive, now) &&
			(p.firstIssuedAt.IsZero() || now.Sub(p.firstIssuedAt) <= time.Duration(p.directive.TrialSeconds)*time.Second) {
			ack.HasDirective, ack.Directive = true, p.directive
			if p.firstIssuedAt.IsZero() {
				p.firstIssuedAt = now
			}
			p.lastIssuedReportSeq = report.Sequence
		}
		if p := &cfg.routeTxn; c.routeDirectives && p.active && p.outcome == (pathtelemetry.RouteOutcome{}) &&
			p.agentBoot == report.Boot && report.Sequence > p.afterSeq &&
			!now.Before(p.queuedAt) && now.Sub(p.queuedAt) <= 3*time.Second &&
			cfg.pathTrial.active == false {
			ack.HasRouteDirective, ack.RouteDirective = true, p.directive
			p.lastIssuedReportSeq = report.Sequence
		}
		body, err = wmproto.AppendAckV3(buf[:0], &ack)
		if err != nil {
			return 0, err
		}
	} else {
		body = wmproto.AppendAck(buf[:0], &wmproto.AckBody{AgentBoot: report.Boot, ReportSeq: report.Sequence})
	}
	cfg.outSeq++
	h := wmproto.Header{
		Type:     wmproto.Ack,
		Network:  c.network,
		Sender:   c.self,
		Boot:     c.boot,
		Exchange: report.Exchange,
		Sequence: cfg.outSeq,
		KeyID:    cfg.keys[k].keyID,
	}
	if c.protocolV3 && report.WireVersion >= 3 {
		return cfg.keys[k].codec.EncodeV3(dst, h, body, report.MaxVersion)
	}
	return cfg.keys[k].codec.Encode(dst, h, body)
}

// alive moves a node's liveness forward to a time the controller itself
// vouches for (the issue time of a challenge the agent echoed), and clears the
// stale flag only if that time is still within the stale TTL.
func (c *Controller) alive(n *Node, provenAt, now time.Time) {
	if provenAt.After(n.LastSeen) {
		n.LastSeen = provenAt
	}
	if n.Stale && now.Sub(n.LastSeen) <= c.staleTTL {
		n.Stale = false
		c.changes++
	}
}

// duplicateAPOwner rejects conflicting locally owned BSSID claims from fresh
// authenticated reports. Candidate cache observations never assert ownership.
func (c *Controller) duplicateAPOwner(sender wmproto.NodeID, incoming *pathtelemetry.Extras, now time.Time) bool {
	for i := range c.nodes {
		n := &c.nodes[i]
		if !n.used || n.ID == sender || !n.HasPathTelemetry || now.Sub(n.LastReport) > c.staleTTL {
			continue
		}
		for a := 0; a < incoming.NumAPBSS; a++ {
			for b := 0; b < n.PathTelemetry.NumAPBSS; b++ {
				if incoming.APBSS[a].BSSID == n.PathTelemetry.APBSS[b].BSSID {
					return true
				}
			}
		}
	}
	return false
}

// A client prefix is DHCP/lease ownership, not a fleeting radio candidate.
// Missing telemetry or a stale node never transfers that ownership. A future
// root-owned lease withdrawal protocol must explicitly release the claim.
func (c *Controller) checkClientRouteClaim(sender wmproto.NodeID, incoming pathtelemetry.ClientRoute) error {
	if !incoming.Present {
		return nil
	}
	if c.claimStore != nil {
		if err := c.claimStoreCurrent(); err != nil {
			return err
		}
		return c.checkDurableClaim(sender, incoming)
	}
	for i := range c.nodes {
		n := &c.nodes[i]
		if !n.used || !n.ClientRouteClaim.Present {
			continue
		}
		old := n.ClientRouteClaim
		if n.ID != sender {
			if old.Prefix.Contains(incoming.Prefix.Addr()) || incoming.Prefix.Contains(old.Prefix.Addr()) {
				return ErrDuplicate
			}
			continue
		}
		if incoming.DHCPGeneration < old.DHCPGeneration || incoming.LeaseGeneration < old.LeaseGeneration ||
			incoming.Prefix != old.Prefix || incoming.Gateway != old.Gateway ||
			incoming.ClientIf != old.ClientIf || incoming.BackhaulIf != old.BackhaulIf {
			return ErrDuplicate
		}
	}
	return nil
}

func (c *Controller) storeReport(h wmproto.Header, body []byte, pathExtras pathtelemetry.Extras, provenAt, now time.Time) error {
	var rb wmproto.ReportBody
	if err := wmproto.ParseReport(body, &rb, h.WireVersion); err != nil {
		return err
	}
	rec := c.slotFor(h.Sender, now)
	if rec == nil {
		return ErrCapacity
	}
	if err := c.persistClientClaim(h.Sender, pathExtras.ClientRoute, now); err != nil {
		return err
	}
	if !rec.used || rec.Boot != h.Boot {
		c.changes++
		rec.LastSeen = time.Time{}
	}
	rec.used = true
	rec.ID = h.Sender
	rec.Boot = h.Boot
	rec.Sequence = h.Sequence
	rec.Radios = rb.Radios
	rec.NumRadios = rb.NumRadios
	rec.Links = rb.Links
	rec.NumLinks = rb.NumLinks
	// Expose service-path proofs only through the enrolled, expiring verifier.
	pathExtras.ServicePath = pathtelemetry.ServicePath{}
	rec.PathTelemetry = pathExtras
	if pathExtras.ClientRoute.Present {
		rec.ClientRouteClaim = pathExtras.ClientRoute
	}
	rec.HasPathTelemetry = h.WireVersion >= 3 && rb.NumExtras > 0
	rec.PathOutcome = rb.Outcome
	if rb.NumPositions > 0 {
		rec.Position = rb.Positions[0]
		rec.HasPosition = true
	} else {
		rec.Position = wmproto.PositionRecord{}
		rec.HasPosition = false
	}
	rec.Reports++
	if provenAt.After(rec.LastReport) {
		rec.LastReport = provenAt
	}
	c.alive(&rec.Node, provenAt, now)
	return nil
}

func (c *Controller) find(id wmproto.NodeID) *Node {
	for i := range c.nodes {
		if c.nodes[i].used && c.nodes[i].ID == id {
			return &c.nodes[i].Node
		}
	}
	return nil
}

// slotFor returns the record for id, a free record, or the oldest to evict.
func (c *Controller) slotFor(id wmproto.NodeID, now time.Time) *nodeRecord {
	free, oldest := -1, -1
	for i := range c.nodes {
		r := &c.nodes[i]
		if !r.used {
			if free < 0 {
				free = i
			}
			continue
		}
		if r.ID == id {
			return r
		}
		if r.ClientRouteClaim.Present {
			continue // DHCP ownership cannot be evicted by a newer reporter
		}
		if oldest < 0 || r.LastSeen.Before(c.nodes[oldest].LastSeen) {
			oldest = i
		}
	}
	if free >= 0 {
		c.nodes[free] = nodeRecord{}
		return &c.nodes[free]
	}
	if oldest >= 0 {
		c.nodes[oldest] = nodeRecord{}
		return &c.nodes[oldest]
	}
	return nil
}

// NeedsQuery reports whether a Query should be sent to agent id's verified
// boot now: one is pinned, and the steady cadence or the retry schedule says so.
func (c *Controller) NeedsQuery(id wmproto.NodeID, now time.Time) bool {
	if _, _, ok := c.ex.PinnedTarget(id); !ok {
		return false
	}
	return c.ex.QueryDue(id, now)
}

// Unanswered reports whether the newest Query to id's verified boot is still
// waiting for its Report.
func (c *Controller) Unanswered(id wmproto.NodeID) bool { return c.ex.Unanswered(id) }

// BuildPinned issues a fresh challenge to id's verified boot and encodes the
// Query into dst.
func (c *Controller) BuildPinned(id wmproto.NodeID, dst []byte, now time.Time) (int, error) {
	cfg := c.findAgent(id)
	if cfg == nil {
		return 0, ErrUnknownAgent
	}
	boot, seq, ok := c.ex.PinnedTarget(id)
	if !ok || !cfg.havePinned || cfg.pinnedBoot != boot {
		return 0, ErrNoContact
	}
	k := cfg.pinnedKey
	codec := cfg.keys[k].codec
	if !cfg.haveSess || cfg.sessKey != k || cfg.sessBoot != boot || cfg.sessPub != cfg.pinnedPub {
		if err := c.deriveSession(codec, boot, &cfg.pinnedPub); err != nil {
			return 0, err
		}
		cfg.haveSess, cfg.sessKey, cfg.sessBoot, cfg.sessPub = true, k, boot, cfg.pinnedPub
	}
	chal, err := c.challenge()
	if err != nil {
		return 0, err
	}
	if err := c.ex.IssueChallenge(id, chal, now); err != nil {
		return 0, err
	}
	return c.encodeQuery(cfg, codec, k, 0, boot, seq, chal, dst)
}

// deriveSession installs on codec the session key for one agent boot, from
// this run's ephemeral key and the public key that boot announced.
func (c *Controller) deriveSession(codec *wmproto.Codec, boot wmproto.BootID, pub *[wmproto.PubKeySize]byte) error {
	peer, err := ecdh.X25519().NewPublicKey(pub[:])
	if err != nil {
		return wmproto.ErrBody
	}
	shared, err := c.priv.ECDH(peer)
	if err != nil {
		return wmproto.ErrBody
	}
	key := codec.DeriveSession(shared, boot, c.boot, pub, &c.pub)
	clear(shared)
	codec.SetSession(key)
	clear(key[:])
	return nil
}

func (c *Controller) challenge() (wmproto.ExchangeID, error) {
	var chal wmproto.ExchangeID
	if _, err := io.ReadFull(c.rng, chal[:]); err != nil {
		return chal, err
	}
	if chal == (wmproto.ExchangeID{}) {
		chal[0] = 1 // never issue the zero challenge
	}
	return chal, nil
}

func (c *Controller) encodeQuery(cfg *agentCfg, codec *wmproto.Codec, k int, flags uint16, boot wmproto.BootID, seq uint64, chal wmproto.ExchangeID, dst []byte) (int, error) {
	var buf [wmproto.QueryBodySize]byte
	body := wmproto.AppendQuery(buf[:0], &wmproto.QueryBody{AgentBoot: boot, AgentSeq: seq, CtrlPub: c.pub})
	cfg.outSeq++
	h := wmproto.Header{
		Type:     wmproto.Query,
		Flags:    flags,
		Network:  c.network,
		Sender:   c.self,
		Boot:     c.boot,
		Exchange: chal,
		Sequence: cfg.outSeq,
		KeyID:    cfg.keys[k].keyID,
	}
	if c.protocolV3 {
		return codec.EncodeCapableV2(dst, h, body)
	}
	return codec.Encode(dst, h, body)
}

// Maintain flags nodes not seen within the stale TTL as stale, keeping their
// last-known-good state for recovery rather than deleting it.
func (c *Controller) Maintain(now time.Time) {
	for i := range c.nodes {
		r := &c.nodes[i]
		if r.used && !r.Stale && now.Sub(r.LastSeen) > c.staleTTL {
			r.Stale = true
			c.changes++
		}
		if old := r.used && !r.Stale && now.Sub(r.LastReport) > c.staleTTL; old != r.TelemetryStale {
			r.TelemetryStale = old
			c.changes++
		}
	}
}

// Changes counts membership events: a node joining, restarting, going stale or
// coming back. A caller that publishes the view can compare it between ticks
// to publish at once when something happened instead of on a timer.
func (c *Controller) Changes() uint64 { return c.changes }

// Agents returns the configured agent ids into dst and the count written.
func (c *Controller) Agents(dst []wmproto.NodeID) int {
	n := 0
	for i := range c.agents {
		if c.agents[i].used && n < len(dst) {
			dst[n] = c.agents[i].id
			n++
		}
	}
	return n
}

// Nodes copies the current node view into dst and returns the count written.
func (c *Controller) Nodes(dst []Node) int {
	n := 0
	for i := range c.nodes {
		if c.nodes[i].used && n < len(dst) {
			dst[n] = c.nodes[i].Node
			n++
		}
	}
	return n
}

// NodeCount returns the number of nodes currently in the view.
func (c *Controller) NodeCount() int {
	n := 0
	for i := range c.nodes {
		if c.nodes[i].used {
			n++
		}
	}
	return n
}
