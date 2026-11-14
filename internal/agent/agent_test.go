package agent_test

import (
	"bytes"
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

var (
	netID   = wmproto.NetworkID{9, 8, 7, 6, 5, 4, 3, 2}
	ctrlID  = wmproto.NodeID{0xc0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2}
	agentID = wmproto.NodeID{0xa1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	key     = bytes.Repeat([]byte{0x33}, wmproto.KeySize)
)

type seqReader struct{ n byte }

func (r *seqReader) Read(p []byte) (int, error) {
	for i := range p {
		r.n++
		p[i] = r.n
	}
	return len(p), nil
}

type fakeNeighbors struct{ n int }

func (f fakeNeighbors) Links(dst []wmproto.LinkRecord, now time.Time) int {
	for i := 0; i < f.n && i < len(dst); i++ {
		dst[i] = wmproto.LinkRecord{LocalRadio: 0, Peer: [6]byte{0x02, byte(i + 1)}, Confidence: 20, Flags: 1}
	}
	return f.n
}

func newAgentWith(t *testing.T, neigh agent.NeighborSource, keyID uint16, k []byte, seed byte) *agent.Agent {
	t.Helper()
	ag, err := agent.New(agent.Config{
		Network:    netID,
		Self:       agentID,
		Controller: ctrlID,
		KeyID:      keyID,
		Key:        k,
		Neighbors:  neigh,
		RNG:        &seqReader{n: seed},
	})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	return ag
}

func newAgent(t *testing.T, neigh agent.NeighborSource) *agent.Agent {
	return newAgentWith(t, neigh, 3, key, 100)
}

func newControllerSeed(t *testing.T, seed byte) *controller.Controller {
	t.Helper()
	c, err := controller.New(netID, ctrlID, &seqReader{n: seed})
	if err != nil {
		t.Fatalf("controller.New: %v", err)
	}
	if err := c.AddAgent(agentID, 3, key); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	return c
}

func newController(t *testing.T) *controller.Controller { return newControllerSeed(t, 0) }

// announce delivers one Announce from ag to c and returns the verdict.
func announce(t *testing.T, c *controller.Controller, ag *agent.Agent, now time.Time) (wmproto.Verdict, error) {
	t.Helper()
	var buf, ack [wmproto.MaxDatagram]byte
	n, err := ag.Announce(buf[:], now)
	if err != nil {
		t.Fatalf("Announce: %v", err)
	}
	_, v, out, herr := c.HandleInbound(buf[:n], ack[:], now)
	if out != nil {
		t.Fatal("an announce must not be answered directly")
	}
	return v, herr
}

// wire is the datagrams of one query/report/ack round, kept for replaying.
type wire struct{ query, report, ack []byte }

// exchange runs one full round and fails the test if any leg is refused.
func exchange(t *testing.T, c *controller.Controller, ag *agent.Agent, now time.Time) wire {
	t.Helper()
	var q, r, a, tmp [wmproto.MaxDatagram]byte
	qn, _, err := c.BuildQuery(agentID, q[:], now)
	if err != nil {
		t.Fatalf("BuildQuery: %v", err)
	}
	report, err := ag.HandleInbound(q[:qn], r[:], now)
	if err != nil || report == nil {
		t.Fatalf("agent handle query: err=%v report=%v", err, report != nil)
	}
	sender, v, ack, err := c.HandleInbound(report, a[:], now)
	if err != nil || v != wmproto.VerdictFresh || sender != agentID || ack == nil {
		t.Fatalf("controller accept: err=%v verdict=%v sender=%x ack=%v", err, v, sender, ack != nil)
	}
	if out, err := ag.HandleInbound(ack, tmp[:], now); err != nil || out != nil {
		t.Fatalf("agent handle ack: err=%v out=%v", err, out != nil)
	}
	return wire{
		query:  append([]byte(nil), q[:qn]...),
		report: append([]byte(nil), report...),
		ack:    append([]byte(nil), ack...),
	}
}

// connect announces and completes the first round, which pins the agent's boot.
func connect(t *testing.T, c *controller.Controller, ag *agent.Agent, now time.Time) wire {
	t.Helper()
	if v, err := announce(t, c, ag, now); v != wmproto.VerdictProbe || err != nil {
		t.Fatalf("first announce: verdict=%v err=%v, want probe", v, err)
	}
	return exchange(t, c, ag, now)
}

func TestAgentNewValidation(t *testing.T) {
	if _, err := agent.New(agent.Config{Network: netID, Self: agentID, Neighbors: fakeNeighbors{}}); err != agent.ErrIdentity {
		t.Fatalf("missing controller: got %v want ErrIdentity", err)
	}
	if _, err := agent.New(agent.Config{Network: netID, Self: agentID, Controller: ctrlID, Key: key}); err == nil {
		t.Fatal("nil neighbor source should fail")
	}
}

// TestFullExchange runs the whole announce -> query -> report -> ack cycle
// between a real agent and a real controller with no sockets.
func TestFullExchange(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 3})
	t0 := time.Unix(5000, 0)

	var q [wmproto.MaxDatagram]byte
	if _, _, err := c.BuildQuery(agentID, q[:], t0); err != controller.ErrNoContact {
		t.Fatalf("query before any announce: got %v want ErrNoContact", err)
	}
	if c.NeedsQuery(agentID, t0) {
		t.Fatal("an agent that never announced cannot be queried")
	}
	w := connect(t, c, ag, t0)
	if !ag.ControllerAlive() {
		t.Fatal("agent should mark controller alive after a full round")
	}
	var nodes [controller.MaxAgents]controller.Node
	if n := c.Nodes(nodes[:]); n != 1 || nodes[0].NumLinks != 3 {
		t.Fatalf("graph: n=%d links=%d want 1/3", n, nodes[0].NumLinks)
	}

	// Replaying the captured report fails after the challenge is consumed.
	var ack [wmproto.MaxDatagram]byte
	if _, v, _, err := c.HandleInbound(w.report, ack[:], t0); err != wmproto.ErrChallenge || v != wmproto.VerdictDrop {
		t.Fatalf("replayed report: verdict=%v err=%v", v, err)
	}

	// A second round advances the agent's sequence and is accepted again.
	exchange(t, c, ag, t0.Add(time.Second))
	c.Nodes(nodes[:])
	if nodes[0].Sequence != 3 { // announce, report, report
		t.Fatalf("report sequence=%d want 3", nodes[0].Sequence)
	}
}

func TestLostReportIsRetriedWithinSeconds(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(5000, 0)
	connect(t, c, ag, t0)

	// The agent answers, but the report is lost on the air.
	var q, r, ack [wmproto.MaxDatagram]byte
	qn, _, _ := c.BuildQuery(agentID, q[:], t0.Add(time.Second))
	lost, err := ag.HandleInbound(q[:qn], r[:], t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	lost = append([]byte(nil), lost...)
	if c.NeedsQuery(agentID, t0.Add(time.Second+wmproto.RetryMin-time.Millisecond)) {
		t.Fatal("re-queried before the report had RetryMin to arrive")
	}
	retry := t0.Add(time.Second + wmproto.RetryMin)
	if !c.NeedsQuery(agentID, retry) {
		t.Fatalf("still not re-queried %v after a lost report", wmproto.RetryMin)
	}
	exchange(t, c, ag, retry)
	// The retry consumed the exchange: a late copy of the lost report is spent.
	if _, _, _, err := c.HandleInbound(lost, ack[:], retry); err != wmproto.ErrChallenge {
		t.Fatalf("late report after the exchange completed: got %v want ErrChallenge", err)
	}
}

func TestSlowReportSurvivesOneRequery(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(5000, 0)
	connect(t, c, ag, t0)

	// The first report is slow, not lost: the controller re-queries meanwhile.
	var q1, q2, r1, r2, ack [wmproto.MaxDatagram]byte
	at := t0.Add(2 * time.Second)
	n1, _, _ := c.BuildQuery(agentID, q1[:], at)
	slow, err := ag.HandleInbound(q1[:n1], r1[:], at)
	if err != nil {
		t.Fatal(err)
	}
	n2, _, _ := c.BuildQuery(agentID, q2[:], at.Add(wmproto.RetryMin))
	second, err := ag.HandleInbound(q2[:n2], r2[:], at.Add(wmproto.RetryMin))
	if err != nil {
		t.Fatal(err)
	}
	if _, v, _, err := c.HandleInbound(slow, ack[:], at.Add(wmproto.RetryMin)); err != nil || v != wmproto.VerdictFresh {
		t.Fatalf("slow report for the superseded challenge: verdict %v err %v", v, err)
	}
	// One accepted report spends both outstanding challenges.
	if _, _, _, err := c.HandleInbound(second, ack[:], at.Add(wmproto.RetryMin)); err != wmproto.ErrChallenge {
		t.Fatalf("second report for the same exchange: got %v want ErrChallenge", err)
	}
}

func TestReplayedAnnounceProvesNothing(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(5000, 0)
	connect(t, c, ag, t0)

	var buf, ack [wmproto.MaxDatagram]byte
	n, _ := ag.Announce(buf[:], t0.Add(time.Second))
	if _, v, _, err := c.HandleInbound(buf[:n], ack[:], t0.Add(time.Second)); v != wmproto.VerdictFresh || err != nil {
		t.Fatalf("live announce: verdict=%v err=%v", v, err)
	}
	// The same bytes again, as an attacker on the link would resend them. It
	// must not refresh liveness or be allowed to move the agent's address.
	late := t0.Add(10 * time.Minute)
	if _, v, _, err := c.HandleInbound(buf[:n], ack[:], late); v != wmproto.VerdictDrop || err != wmproto.ErrReplay {
		t.Fatalf("replayed announce: verdict=%v err=%v", v, err)
	}
	c.Maintain(late)
	var nodes [controller.MaxAgents]controller.Node
	c.Nodes(nodes[:])
	if !nodes[0].Stale {
		t.Fatal("a replayed announce kept a silent node looking alive")
	}
}

func TestRestartedAgentIsProbedBeforeItIsTrusted(t *testing.T) {
	c := newController(t)
	old := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(5000, 0)
	connect(t, c, old, t0)
	var oldAnn [wmproto.MaxDatagram]byte
	oldN, _ := old.Announce(oldAnn[:], t0)

	// Same node, new process: new boot id and ephemeral key.
	fresh := newAgentWith(t, fakeNeighbors{n: 2}, 3, key, 7)
	if fresh.Boot() == old.Boot() {
		t.Fatal("test needs distinct boot ids")
	}
	quiet := t0.Add(time.Second)
	if v, err := announce(t, c, fresh, quiet); v != wmproto.VerdictProbe || err != nil {
		t.Fatalf("new boot: verdict=%v err=%v, want probe", v, err)
	}
	// Probed, not trusted: the view still shows the verified boot.
	var before [controller.MaxAgents]controller.Node
	c.Nodes(before[:])
	if before[0].Boot != old.Boot() {
		t.Fatal("an unanswered announce changed the verified boot")
	}
	var q [wmproto.MaxDatagram]byte
	if _, probe, err := c.BuildQuery(agentID, q[:], quiet); err != nil || !probe {
		t.Fatalf("query to the candidate: probe=%v err=%v", probe, err)
	}
	exchange(t, c, fresh, quiet.Add(wmproto.RetryAfter))
	if _, probe, err := c.BuildQuery(agentID, q[:], quiet.Add(2*wmproto.RetryAfter)); err != nil || probe {
		t.Fatalf("after the report the new boot should be pinned: probe=%v err=%v", probe, err)
	}
	var nodes [controller.MaxAgents]controller.Node
	c.Nodes(nodes[:])
	if nodes[0].Boot != fresh.Boot() || nodes[0].NumLinks != 2 {
		t.Fatalf("view not updated to the new boot: %x links=%d", nodes[0].Boot, nodes[0].NumLinks)
	}
	// A recording from the previous boot can never become a candidate again,
	// even long after the current boot has gone quiet.
	var ack [wmproto.MaxDatagram]byte
	if _, v, _, err := c.HandleInbound(oldAnn[:oldN], ack[:], quiet.Add(time.Hour)); v != wmproto.VerdictDrop || err != wmproto.ErrStale {
		t.Fatalf("old-boot announce after re-pin: verdict=%v err=%v, want drop", v, err)
	}
}

func TestRecordedControllerTrafficIsRejectedAfterRestart(t *testing.T) {
	ag := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(5000, 0)
	c1 := newController(t)
	recorded := connect(t, c1, ag, t0)

	// The controller restarts: new boot id, new ephemeral key, empty state.
	c2 := newControllerSeed(t, 40)
	connect(t, c2, ag, t0.Add(time.Minute))

	var r [wmproto.MaxDatagram]byte
	if out, err := ag.HandleInbound(recorded.query, r[:], t0.Add(2*time.Minute)); err != wmproto.ErrStale || out != nil {
		t.Fatalf("recorded query from the old controller boot: out=%v err=%v, want ErrStale and no report", out != nil, err)
	}
	if _, err := ag.HandleInbound(recorded.ack, r[:], t0.Add(2*time.Minute)); err == nil {
		t.Fatal("recorded ack from the old controller boot was accepted")
	}
	// The live controller is unaffected.
	exchange(t, c2, ag, t0.Add(3*time.Minute))
}

func TestRecordedQueryIsRejectedAfterAgentRestart(t *testing.T) {
	c := newController(t)
	old := newAgent(t, fakeNeighbors{n: 1})
	recorded := connect(t, c, old, time.Unix(5000, 0))

	fresh := newAgentWith(t, fakeNeighbors{n: 1}, 3, key, 7)
	var buf, r [wmproto.MaxDatagram]byte
	fresh.Announce(buf[:], time.Unix(5001, 0))
	if out, err := fresh.HandleInbound(recorded.query, r[:], time.Unix(5001, 0)); err != wmproto.ErrStale || out != nil {
		t.Fatalf("query naming the previous boot: out=%v err=%v", out != nil, err)
	}
	if fresh.ControllerAlive() {
		t.Fatal("a recorded query made the controller look alive")
	}
}

func TestAckOnlyCountsForTheReportItNames(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(5000, 0)
	first := connect(t, c, ag, t0)
	var tmp [wmproto.MaxDatagram]byte
	if _, err := ag.HandleInbound(first.ack, tmp[:], t0); err == nil {
		t.Fatal("the same ack was accepted twice")
	}
	// A later report is outstanding; the earlier ack must not settle it.
	var q, r [wmproto.MaxDatagram]byte
	qn, _, _ := c.BuildQuery(agentID, q[:], t0.Add(time.Second))
	if _, err := ag.HandleInbound(q[:qn], r[:], t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.HandleInbound(first.ack, tmp[:], t0.Add(time.Second)); err == nil {
		t.Fatal("an ack for an earlier report settled a later one")
	}
}

func TestKeyRotationOverlap(t *testing.T) {
	newKey := bytes.Repeat([]byte{0x44}, wmproto.KeySize)
	c := newController(t)
	if err := c.AddAgent(agentID, 4, newKey); err != nil {
		t.Fatalf("second key for the same agent: %v", err)
	}
	if err := c.AddAgent(agentID, 4, newKey); err != controller.ErrDuplicate {
		t.Fatalf("same key id twice: got %v want ErrDuplicate", err)
	}
	if err := c.AddAgent(agentID, 5, key); err != controller.ErrCapacity {
		t.Fatalf("third key: got %v want ErrCapacity", err)
	}
	var ids [controller.MaxAgents]wmproto.NodeID
	if n := c.Agents(ids[:]); n != 1 {
		t.Fatalf("a second key must not create a second agent: n=%d", n)
	}

	t0 := time.Unix(5000, 0)
	connect(t, c, newAgent(t, fakeNeighbors{n: 1}), t0) // still on the old key

	// The agent is restarted with the replacement key.
	rotated := newAgentWith(t, fakeNeighbors{n: 1}, 4, newKey, 7)
	later := t0.Add(time.Second)
	if v, err := announce(t, c, rotated, later); v != wmproto.VerdictProbe || err != nil {
		t.Fatalf("announce under the new key: verdict=%v err=%v", v, err)
	}
	exchange(t, c, rotated, later.Add(wmproto.RetryAfter))
	exchange(t, c, rotated, later.Add(2*wmproto.RetryAfter))
}

// A control key that leaks later must not open reports recorded earlier: the
// report is sealed under a session key that also needs an ephemeral secret.
func TestRecordedReportNeedsMoreThanTheControlKey(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 1})
	w := connect(t, c, ag, time.Unix(5000, 0))

	thief, _ := wmproto.NewCodec(netID, 3, key)
	if _, _, err := thief.Decode(w.report, agentID); err != wmproto.ErrSession {
		t.Fatalf("control key alone: got %v want ErrSession", err)
	}
	// The public halves of the handshake are visible to the thief, since the
	// control key opens Announce and Query; they are not enough.
	_, qb, err := thief.Decode(w.query, ctrlID)
	if err != nil {
		t.Fatalf("the control key should open the query: %v", err)
	}
	var q wmproto.QueryBody
	if err := wmproto.ParseQuery(qb, &q); err != nil {
		t.Fatal(err)
	}
	var agentPub [wmproto.PubKeySize]byte // unknown to this test; any guess will do
	guess := thief.DeriveSession(q.CtrlPub[:], q.AgentBoot, wmproto.BootID{1}, &agentPub, &q.CtrlPub)
	thief.SetSession(guess)
	if _, _, err := thief.Decode(w.report, agentID); err != wmproto.ErrAuth {
		t.Fatalf("control key plus public values: got %v want ErrAuth", err)
	}
}

func TestMaintainFlagsStale(t *testing.T) {
	c := newController(t)
	c.SetStaleTTL(time.Minute)
	t0 := time.Unix(2000, 0)
	connect(t, c, newAgent(t, fakeNeighbors{n: 0}), t0)
	c.Maintain(t0.Add(2 * time.Minute))
	var nodes [controller.MaxAgents]controller.Node
	c.Nodes(nodes[:])
	if !nodes[0].Stale {
		t.Fatal("node past TTL should be flagged stale but retained")
	}
	if c.NodeCount() != 1 {
		t.Fatal("stale node must be retained as last-known-good")
	}
}

func TestChangesCountsMembershipEventsOnly(t *testing.T) {
	c := newController(t)
	c.SetStaleTTL(time.Minute)
	ag := newAgent(t, fakeNeighbors{n: 0})
	t0 := time.Unix(2000, 0)
	if c.Changes() != 0 {
		t.Fatal("no events before first contact")
	}
	connect(t, c, ag, t0)
	joined := c.Changes()
	if joined == 0 {
		t.Fatal("a node joining is a membership event")
	}
	exchange(t, c, ag, t0.Add(10*time.Second))
	if c.Changes() != joined {
		t.Fatal("a routine report is not a membership event")
	}
	c.Maintain(t0.Add(2 * time.Minute))
	stale := c.Changes()
	if stale == joined {
		t.Fatal("a node going stale is a membership event")
	}
	c.Maintain(t0.Add(3 * time.Minute))
	if c.Changes() != stale {
		t.Fatal("an already stale node must not count again")
	}
	exchange(t, c, ag, t0.Add(4*time.Minute))
	if c.Changes() == stale {
		t.Fatal("a stale node coming back is a membership event")
	}
}

func TestAgentRejectsWrongSender(t *testing.T) {
	c := newController(t)
	ag := newAgent(t, fakeNeighbors{n: 1})
	t0 := time.Unix(6000, 0)
	announce(t, c, ag, t0)

	// Build a query, then corrupt the sender field so it is not the controller.
	var qbuf [wmproto.MaxDatagram]byte
	qn, _, _ := c.BuildQuery(agentID, qbuf[:], t0)
	qbuf[16] ^= 0xff // mangle sender; also breaks the tag
	var rbuf [wmproto.MaxDatagram]byte
	if _, err := ag.HandleInbound(qbuf[:qn], rbuf[:], t0); err == nil {
		t.Fatal("agent accepted a datagram with a tampered sender")
	}
}

func TestAgentBoot(t *testing.T) {
	ag := newAgent(t, fakeNeighbors{n: 1})
	if ag.Boot() == (wmproto.BootID{}) {
		t.Fatal("boot id must be non-zero")
	}
}
