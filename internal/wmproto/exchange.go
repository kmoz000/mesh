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
// Boot pinning. Only a Report that answers a live challenge proves an agent's
// boot is current, so that is the only thing that pins a boot. An Announce
// under the pinned boot is fresh if its sequence advances. An Announce under
// any other boot is unproven: it may be a restart or a recording. It becomes a
// candidate to probe with a Query straight away, so a restarted agent is back
// within one round trip, but it earns no trust until its Report arrives. Boots
// the agent has since left are remembered and never probed again, and a fresh
// Announce from the pinned boot cancels a candidate, so a recording gains
// nothing beyond one wasted Query.
//
// MaxAgents bounds memory the same way topology.Table bounds peer state: a
// fixed array with hole-safe lookup and oldest-entry eviction at capacity.
const MaxAgents = 128

const (
	// QueryInterval is the steady cadence of the query/report/ack exchange
	// once the previous one has completed. It sits just under the 2 s it is
	// meant to land on so a tick that fires a little early still counts.
	QueryInterval = 1750 * time.Millisecond
	// RetryMin is the wait before the first re-query of an unanswered Query.
	// Each further unanswered Query doubles the wait, up to RetryAfter, so a
	// lost datagram costs half a second while a dead agent costs one Query
	// every RetryAfter.
	RetryMin = 500 * time.Millisecond
	// RetryAfter caps the re-query backoff. It is deliberately far shorter
	// than the challenge lifetime.
	RetryAfter = 6 * time.Second
	// candidateTTL bounds how long an unanswered candidate boot is probed.
	candidateTTL = 30 * time.Second
)

// Verdict is how the controller should treat an authenticated agent message.
type Verdict uint8

const (
	// VerdictDrop: replayed or not currently credible; learn nothing from it.
	VerdictDrop Verdict = iota
	// VerdictFresh: proven current; safe to refresh liveness and the address.
	VerdictFresh
	// VerdictProbe: an unproven boot; query its source, but keep the verified
	// address and liveness untouched until a Report answers.
	VerdictProbe
)

type agentState struct {
	used        bool
	id          NodeID
	boot        BootID
	haveBoot    bool
	seq         uint64
	haveSeq     bool
	challenge   ExchangeID
	pending     bool
	challengeAt time.Time
	// The challenge the pending one replaced. A re-query must not strand a
	// Report that was merely slow, so the superseded challenge stays
	// answerable until either is consumed.
	prev      ExchangeID
	havePrev  bool
	prevAt    time.Time
	tries     uint8 // Queries issued in a row without an accepted Report
	lastSeen  time.Time
	lastFresh time.Time // last message proven current under the pinned boot

	// Boots this agent has since moved on from. Boot ids are random and never
	// reused, so an Announce under one of these can only be a recording.
	retired  [8]BootID
	nRetired uint8

	cand     bool // an unproven boot awaiting a challenge round trip
	candBoot BootID
	candSeq  uint64
	candAt   time.Time
}

// Controller tracks pending challenges and accepted sequences per agent.
type Controller struct {
	agents [MaxAgents]agentState
	last   time.Time // most recent now observed, for the monotonic guard
}

// IssueChallenge records a fresh challenge for id and returns the slot it used.
// challenge must be unpredictable and non-repeating; Controller does not
// generate randomness. now is the issue time used for expiry. A second
// IssueChallenge for the same agent before a report supersedes the pending
// challenge: the latest two outstanding queries can be answered, and accepting
// a Report for either consumes both.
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
	if s.pending {
		s.prev, s.prevAt, s.havePrev = s.challenge, s.challengeAt, true
		if s.tries < 16 {
			s.tries++
		}
	} else {
		s.havePrev, s.tries = false, 0
	}
	s.challenge = challenge
	s.pending = true
	s.challengeAt = now
	s.lastSeen = now
	return nil
}

// AcceptReport validates a decoded Report header against the agent's pending
// challenge and sequence state, then consumes the challenge. The caller must
// have already authenticated the datagram with Codec.Decode. On success the
// report may be processed; on error it must be dropped. Errors: ErrType if h is
// not a Report, ErrIdentity for an empty sender, ErrChallenge if no matching
// unexpired challenge is pending, ErrClock if now precedes the last observed
// time, and ErrReplay for a stale or repeated sequence within the same boot.
func (c *Controller) AcceptReport(h Header, now time.Time) error {
	if h.Type != Report {
		return ErrType
	}
	if h.Sender == (NodeID{}) {
		return ErrIdentity
	}
	if now.Before(c.last) {
		return ErrClock
	}
	c.last = now
	s := c.find(h.Sender)
	if s == nil || !s.pending {
		return ErrChallenge
	}
	issued := s.challengeAt
	switch {
	case s.challenge == h.Exchange:
	case s.havePrev && s.prev == h.Exchange:
		issued = s.prevAt
	default:
		return ErrChallenge
	}
	if now.Sub(issued) > time.Duration(ReportLease)*time.Second {
		if issued.Equal(s.challengeAt) {
			s.pending = false
		}
		s.havePrev = false
		return ErrChallenge
	}
	// Sequence ordering is scoped to the boot. A new boot id is a legitimate
	// restart and resets the sequence; within a boot the sequence must strictly
	// increase. The one-shot challenge above already blocks cross-boot replay.
	if s.haveBoot && s.boot == h.Boot {
		if s.haveSeq && h.Sequence <= s.seq {
			return ErrReplay
		}
	}
	if s.haveBoot && s.boot != h.Boot {
		s.retired[s.nRetired%uint8(len(s.retired))] = s.boot
		s.nRetired++
	}
	s.boot = h.Boot
	s.haveBoot = true
	s.seq = h.Sequence
	s.haveSeq = true
	s.pending = false
	s.havePrev, s.tries = false, 0
	s.lastSeen = now
	s.lastFresh = now
	s.cand = false
	return nil
}

func (s *agentState) isRetired(boot BootID) bool {
	for i := range s.retired {
		if s.retired[i] == boot && boot != (BootID{}) {
			return true
		}
	}
	return false
}

// ObserveAnnounce classifies an authenticated Announce. See the boot-pinning
// note on Controller for the rules.
func (c *Controller) ObserveAnnounce(h Header, now time.Time) (Verdict, error) {
	if h.Type != Announce {
		return VerdictDrop, ErrType
	}
	if h.Sender == (NodeID{}) {
		return VerdictDrop, ErrIdentity
	}
	if now.Before(c.last) {
		return VerdictDrop, ErrClock
	}
	c.last = now
	s := c.slotFor(h.Sender, now)
	if s == nil {
		return VerdictDrop, ErrCapacity
	}
	if !s.used {
		s.used = true
		s.id = h.Sender
		s.lastSeen = now
	}
	if s.haveBoot && s.boot == h.Boot {
		if h.Sequence <= s.seq {
			return VerdictDrop, ErrReplay
		}
		s.seq = h.Sequence
		s.lastSeen = now
		s.lastFresh = now
		s.cand = false
		return VerdictFresh, nil
	}
	if s.isRetired(h.Boot) {
		return VerdictDrop, ErrStale
	}
	if s.candBoot == h.Boot && h.Sequence <= s.candSeq {
		return VerdictDrop, ErrReplay
	}
	s.cand = true
	s.candBoot = h.Boot
	s.candSeq = h.Sequence
	s.candAt = now
	return VerdictProbe, nil
}

// Target returns the agent boot and newest authenticated sequence the next
// Query should echo. probe is true when that is an unproven candidate boot
// rather than the pinned one. ok is false when nothing has been heard yet.
func (c *Controller) Target(id NodeID, now time.Time) (boot BootID, seq uint64, probe, ok bool) {
	s := c.find(id)
	if s == nil {
		return BootID{}, 0, false, false
	}
	if s.cand && now.Sub(s.candAt) <= candidateTTL {
		return s.candBoot, s.candSeq, true, true
	}
	if s.haveBoot {
		return s.boot, s.seq, false, true
	}
	return BootID{}, 0, false, false
}

// QueryDue reports whether a Query should be sent to id now. With nothing
// outstanding that is one QueryInterval after the last Query. With a Query
// unanswered it is RetryMin later, doubling per unanswered Query up to
// RetryAfter: loss is retried quickly, a dead agent is not flooded.
func (c *Controller) QueryDue(id NodeID, now time.Time) bool {
	s := c.find(id)
	if s == nil {
		return true
	}
	if !s.pending {
		return now.Sub(s.challengeAt) >= QueryInterval
	}
	return now.Sub(s.challengeAt) >= retryWait(s.tries)
}

func retryWait(tries uint8) time.Duration {
	if tries > 4 {
		return RetryAfter
	}
	if w := RetryMin << tries; w < RetryAfter {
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
