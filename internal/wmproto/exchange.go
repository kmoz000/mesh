package wmproto

import "time"

// Controller holds the authenticated exchange state for the agents that report
// to one controller. It is the server side of the query/report/ack handshake:
//
//	controller --Query(challenge)--> agent
//	agent      --Report(challenge)--> controller   (echoes the challenge)
//	controller --Ack(challenge)----> agent
//
// The challenge is the primary replay defence: IssueChallenge stores a fresh,
// caller-supplied unpredictable ExchangeID per agent, and AcceptReport consumes
// it exactly once. A replayed Report therefore fails because its challenge has
// already been cleared. A per-(agent, boot) strictly increasing sequence orders
// every agent message within one boot, and a monotonic clock guard rejects time
// moving backwards. Controller performs no I/O and is not safe for concurrent use.
//
// Liveness is dated by the controller's own clock, never by arrival. A Report
// proves the agent was alive after its challenge was issued; an Announce echoes
// the newest challenge the agent has answered and proves the same. Both refresh
// liveness to that issue time, not to "now", so a datagram an attacker held
// back and released later cannot make a dead agent look alive: the challenge
// it names is as old as the moment it was really sent.
//
// Each challenge is answered at most once, and a Report also spends every
// challenge issued before the one it answers.
//
// Boot pinning. An agent's boot is pinned only by proof that it is running
// now. An Announce under an unpinned boot proves nothing by itself, whether it
// comes from a restarted agent or from a recording, and the controller keeps
// no state for it. It answers with a probe: a Query whose challenge is a
// cookie only the controller can mint and verify, bound to that agent, boot
// and public key and to the time of issue. A later Announce under the same
// boot that echoes a valid cookie is the proof (see Pin), and it is accepted
// only if the cookie was issued after the last moment the pinned boot is
// known to have been alive. Because nothing is stored per unproven boot,
// there is nothing for a flood of recorded Announces to exhaust or displace.
// Boots the agent has since left are remembered and never accepted again.
//
// MaxAgents bounds memory the same way topology.Table bounds peer state: a
// fixed array with hole-safe lookup and oldest-entry eviction at capacity.
const MaxAgents = 128

const (
	// QueryInterval is the steady cadence of the query/report/ack exchange
	// once the previous one has completed. It sits just under the 2 s it is
	// meant to land on so a tick that fires a little early still counts.
	QueryInterval = 1750 * time.Millisecond
	// RetryMin is the wait before re-querying an unanswered Query. The first
	// retryFast re-queries all follow at RetryMin; after that each one doubles
	// the wait, up to RetryAfter. Liveness needs a round trip, so under loss
	// the controller has to get several Queries out inside the stale TTL; a
	// dead agent still ends up costing one Query every RetryAfter.
	RetryMin  = 500 * time.Millisecond
	retryFast = 4
	// RetryAfter caps the re-query backoff. It is deliberately far shorter
	// than the challenge lifetime.
	RetryAfter = 6 * time.Second
)

// Verdict is how the controller should treat an authenticated agent message.
type Verdict uint8

const (
	// VerdictDrop: replayed or not currently credible; learn nothing from it.
	VerdictDrop Verdict = iota
	// VerdictFresh: proven current; safe to refresh liveness and the address.
	VerdictFresh
	// VerdictProbe: an unproven boot. Answer its source with a cookie probe;
	// the verified address and liveness stay untouched.
	VerdictProbe
	// VerdictNudge: authentic and in order under the pinned boot, but it names
	// no challenge the controller remembers, so it dates nothing. Worth a
	// Query now; liveness and address stay as they are.
	VerdictNudge
	// VerdictRepeat: another copy of the newest Announce already seen from
	// the pinned boot (it arrives over each path the agent has). It proves
	// nothing new, but it does say where else the agent can be reached.
	VerdictRepeat
	// VerdictPinned: an unpinned boot just proved itself by echoing a valid
	// cookie and is now the pinned boot. Query it at its source now.
	VerdictPinned
)

// recentChallenges is how many issued challenges per agent stay answerable by
// a Report and nameable by an Announce. Queries go out every two seconds, or
// every half second while one is unanswered, so this spans at least four
// seconds: a Report that is merely slow is not stranded by the re-queries sent
// while it was in flight.
const recentChallenges = 8

type issued struct {
	id   ExchangeID
	at   time.Time
	used bool // answered by a Report, or older than one that was
}

type agentState struct {
	used     bool
	id       NodeID
	boot     BootID
	haveBoot bool
	seq      uint64 // newest sequence seen under the pinned boot (Announce or Report)
	haveSeq  bool
	repSeq   uint64 // newest accepted Report sequence under the pinned boot
	haveRep  bool

	// The exchange with the pinned boot.
	challenge   ExchangeID // newest challenge issued
	pending     bool       // and not yet answered
	urgent      bool       // an urgent Announce wants an immediate Query
	challengeAt time.Time
	tries       uint8                    // Queries issued in a row without the newest being answered
	recent      [recentChallenges]issued // ring of issued challenges
	nRecent     uint8

	lastSeen  time.Time
	lastFresh time.Time // newest moment the pinned boot is proven to have been alive

	// Boots this agent has since moved on from. Boot ids are random and never
	// reused, so an Announce under one of these can only be a recording.
	retired  [8]BootID
	nRetired uint8
}

// Controller tracks pending challenges and accepted sequences per agent.
type Controller struct {
	agents [MaxAgents]agentState
	last   time.Time // most recent now observed, for the monotonic guard
}

// IssueChallenge records a fresh challenge for the exchange with id's pinned
// boot. challenge must be unpredictable and non-repeating; Controller does not
// generate randomness. now is the issue time. Issuing again before a Report
// arrives does not void the earlier challenges: the last recentChallenges stay
// answerable, once each.
func (c *Controller) IssueChallenge(id NodeID, challenge ExchangeID, now time.Time) error {
	if id == (NodeID{}) || challenge == (ExchangeID{}) {
		return ErrIdentity
	}
	if now.Before(c.last) {
		return ErrClock
	}
	c.last = now
	s := c.slotFor(id, now)
	if s == nil {
		return ErrCapacity
	}
	s.used = true
	s.id = id
	s.urgent = false
	if s.pending {
		if s.tries < 16 {
			s.tries++
		}
	} else {
		s.tries = 0
	}
	s.challenge = challenge
	s.pending = true
	s.challengeAt = now
	s.lastSeen = now
	s.push(issued{id: challenge, at: now})
	return nil
}

// Pin makes h's boot the pinned boot of its sender. The caller must have
// authenticated h as an Announce and verified that its Exchange field is a
// cookie this controller issued to exactly that agent, boot and public key at
// provenAt. Pin refuses a boot the agent has left (ErrStale) and a cookie
// issued no later than the pinned boot's last proof of life (ErrChallenge):
// if the pinned boot was alive after the cookie went out, the agent did not
// restart into the boot that echoes it.
func (c *Controller) Pin(h Header, provenAt, now time.Time) error {
	if h.Type != Announce {
		return ErrType
	}
	if h.Sender == (NodeID{}) || h.Exchange == (ExchangeID{}) {
		return ErrIdentity
	}
	if now.Before(c.last) {
		return ErrClock
	}
	c.last = now
	s := c.slotFor(h.Sender, now)
	if s == nil {
		return ErrCapacity
	}
	if s.isRetired(h.Boot) {
		return ErrStale
	}
	if s.haveBoot && (s.boot == h.Boot || !provenAt.After(s.lastFresh)) {
		return ErrChallenge
	}
	if s.haveBoot {
		s.retired[s.nRetired%uint8(len(s.retired))] = s.boot
		s.nRetired++
	}
	s.used, s.id = true, h.Sender
	// Everything issued to the boot it replaces is void. The cookie joins the
	// ring already spent, so later Announces that still echo it are dated.
	s.recent, s.nRecent = [recentChallenges]issued{}, 0
	s.push(issued{id: h.Exchange, at: provenAt, used: true})
	s.boot, s.haveBoot = h.Boot, true
	s.seq, s.haveSeq = h.Sequence, true
	s.repSeq, s.haveRep = 0, false
	s.challenge, s.challengeAt, s.pending, s.tries, s.urgent = ExchangeID{}, time.Time{}, false, 0, false
	s.lastSeen, s.lastFresh = now, provenAt
	return nil
}

func (s *agentState) push(e issued) {
	s.recent[s.nRecent%recentChallenges] = e
	s.nRecent++
}

func (s *agentState) entry(id ExchangeID) *issued {
	if id == (ExchangeID{}) {
		return nil
	}
	for i := range s.recent {
		if s.recent[i].id == id {
			return &s.recent[i]
		}
	}
	return nil
}

// AcceptReport validates a decoded Report header against the agent's
// outstanding challenges and sequence state, then spends the challenge. The
// caller must have already authenticated the datagram with Codec.Decode. On
// success the report may be processed; on error it must be dropped. Errors:
// ErrType if h is not a Report, ErrIdentity for an empty sender, ErrChallenge
// if it answers no unspent, unexpired challenge issued to that boot, ErrClock
// if now precedes the last observed time, ErrStale for a boot the agent has
// left, and ErrReplay for a repeated or older Report within the same boot.
func (c *Controller) AcceptReport(h Header, now time.Time) error {
	_, err := c.AcceptReportAt(h, now)
	return err
}

// AcceptReportAt is AcceptReport that also returns when the challenge the
// Report answered was issued: the agent was alive at some point after that,
// which is the only time the Report proves.
func (c *Controller) AcceptReportAt(h Header, now time.Time) (time.Time, error) {
	if h.Type != Report {
		return time.Time{}, ErrType
	}
	if h.Sender == (NodeID{}) {
		return time.Time{}, ErrIdentity
	}
	if now.Before(c.last) {
		return time.Time{}, ErrClock
	}
	c.last = now
	s := c.find(h.Sender)
	if s == nil {
		return time.Time{}, ErrChallenge
	}
	lease := time.Duration(ReportLease) * time.Second

	if s.haveBoot && h.Boot != s.boot {
		if s.isRetired(h.Boot) {
			return time.Time{}, ErrStale
		}
		return time.Time{}, ErrChallenge
	}
	e := s.entry(h.Exchange)
	if e == nil || e.used {
		return time.Time{}, ErrChallenge
	}
	at := e.at
	if now.Sub(at) > lease {
		e.used = true
		if h.Exchange == s.challenge {
			s.pending = false
		}
		return time.Time{}, ErrChallenge
	}
	// One-shot challenges already block replay; the sequence additionally
	// orders Reports within the boot. It is tracked apart from the Announce
	// sequence so that a Report overtaken by a later Announce still counts.
	if s.haveRep && h.Sequence <= s.repSeq {
		return time.Time{}, ErrReplay
	}
	for i := range s.recent {
		if !s.recent[i].at.After(at) {
			s.recent[i].used = true
		}
	}
	if h.Exchange == s.challenge {
		s.pending, s.tries = false, 0
	}
	s.boot, s.haveBoot = h.Boot, true
	s.repSeq, s.haveRep = h.Sequence, true
	if !s.haveSeq || h.Sequence > s.seq {
		s.seq, s.haveSeq = h.Sequence, true
	}
	s.lastSeen = now
	if at.After(s.lastFresh) {
		s.lastFresh = at
	}
	return at, nil
}

func (s *agentState) isRetired(boot BootID) bool {
	for i := range s.retired {
		if s.retired[i] == boot && boot != (BootID{}) {
			return true
		}
	}
	return false
}

// ObserveAnnounce classifies an authenticated Announce. See the liveness and
// boot-pinning notes on Controller for the rules.
func (c *Controller) ObserveAnnounce(h Header, now time.Time) (Verdict, error) {
	v, _, err := c.ObserveAnnounceAt(h, now)
	return v, err
}

// ObserveAnnounceAt is ObserveAnnounce that, for VerdictFresh, also returns
// when the challenge the Announce echoes was issued, which is the moment the
// Announce vouches for.
func (c *Controller) ObserveAnnounceAt(h Header, now time.Time) (Verdict, time.Time, error) {
	if h.Type != Announce {
		return VerdictDrop, time.Time{}, ErrType
	}
	if h.Sender == (NodeID{}) {
		return VerdictDrop, time.Time{}, ErrIdentity
	}
	if now.Before(c.last) {
		return VerdictDrop, time.Time{}, ErrClock
	}
	c.last = now
	s := c.slotFor(h.Sender, now)
	if s == nil {
		return VerdictDrop, time.Time{}, ErrCapacity
	}
	if !s.used {
		s.used = true
		s.id = h.Sender
		s.lastSeen = now
	}
	if s.haveBoot && s.boot == h.Boot {
		if h.Sequence == s.seq {
			return VerdictRepeat, time.Time{}, ErrReplay
		}
		if h.Sequence < s.seq {
			return VerdictDrop, time.Time{}, ErrReplay
		}
		s.seq = h.Sequence
		s.lastSeen = now
		e := s.entry(h.Exchange)
		if e == nil {
			return VerdictNudge, time.Time{}, nil
		}
		// The agent is hearing our Queries: retry an unanswered one promptly
		// instead of sitting out the backoff.
		s.tries = 0
		if e.at.After(s.lastFresh) {
			s.lastFresh = e.at
		}
		return VerdictFresh, e.at, nil
	}
	if s.isRetired(h.Boot) {
		return VerdictDrop, time.Time{}, ErrStale
	}
	return VerdictProbe, time.Time{}, nil
}

// PinnedTarget returns the pinned boot and its newest authenticated sequence.
func (c *Controller) PinnedTarget(id NodeID) (boot BootID, seq uint64, ok bool) {
	s := c.find(id)
	if s == nil || !s.haveBoot {
		return BootID{}, 0, false
	}
	return s.boot, s.seq, true
}

// RequestQuery marks the agent as needing an immediate Query. The next call
// to QueryDue for this agent returns true regardless of the regular cadence.
// It is a no-op if the agent has no pinned boot (nothing to query).
func (c *Controller) RequestQuery(id NodeID) {
	s := c.find(id)
	if s != nil && s.haveBoot {
		s.urgent = true
	}
}

// QueryDue reports whether a Query should be sent to id's pinned boot now.
// With nothing outstanding that is one QueryInterval after the last Query.
// With the newest Query unanswered it is RetryMin later for the first few,
// then doubling up to RetryAfter: loss is retried quickly, a dead agent is
// not flooded. An urgent request overrides the cadence.
func (c *Controller) QueryDue(id NodeID, now time.Time) bool {
	s := c.find(id)
	if s == nil {
		return true
	}
	if s.urgent {
		return true
	}
	if !s.pending {
		return now.Sub(s.challengeAt) >= QueryInterval
	}
	return now.Sub(s.challengeAt) >= retryWait(s.tries)
}

// Unanswered reports whether the newest Query to the pinned boot is still
// waiting for its Report.
func (c *Controller) Unanswered(id NodeID) bool {
	s := c.find(id)
	return s != nil && s.pending
}

func retryWait(tries uint8) time.Duration {
	if tries < retryFast {
		return RetryMin
	}
	if tries-retryFast > 4 {
		return RetryAfter
	}
	if w := RetryMin << (tries - retryFast + 1); w < RetryAfter {
		return w
	}
	return RetryAfter
}

// Pending reports whether an unexpired challenge is outstanding for id.
func (c *Controller) Pending(id NodeID, now time.Time) bool {
	s := c.find(id)
	if s == nil || !s.pending {
		return false
	}
	return now.Sub(s.challengeAt) <= time.Duration(ReportLease)*time.Second
}

// Count returns the number of agents currently tracked.
func (c *Controller) Count() int {
	n := 0
	for i := range c.agents {
		if c.agents[i].used {
			n++
		}
	}
	return n
}

func (c *Controller) find(id NodeID) *agentState {
	for i := range c.agents {
		if c.agents[i].used && c.agents[i].id == id {
			return &c.agents[i]
		}
	}
	return nil
}

// slotFor returns the slot holding id, else a free slot, else the oldest entry.
func (c *Controller) slotFor(id NodeID, now time.Time) *agentState {
	free, oldest := -1, -1
	for i := range c.agents {
		s := &c.agents[i]
		if !s.used {
			if free < 0 {
				free = i
			}
			continue
		}
		if s.id == id {
			return s
		}
		if oldest < 0 || s.lastSeen.Before(c.agents[oldest].lastSeen) {
			oldest = i
		}
	}
	if free >= 0 {
		s := &c.agents[free]
		*s = agentState{}
		return s
	}
	if oldest >= 0 {
		s := &c.agents[oldest]
		*s = agentState{}
		return s
	}
	return nil
}
