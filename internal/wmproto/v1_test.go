package wmproto

import (
	"testing"
	"time"
)

func announceHeader(seq uint64, boot BootID) Header {
	return Header{Type: Announce, Network: testNet, Sender: testSender, Boot: boot, Sequence: seq, KeyID: 7}
}

func TestReportAndAckNeedSession(t *testing.T) {
	c, _ := NewCodec(testNet, 7, testKey)
	var buf [MaxDatagram]byte
	ack := Header{Type: Ack, Network: testNet, Sender: testSender, Boot: testBoot, Exchange: testChal, Sequence: 1, KeyID: 7}
	var body [AckBodySize]byte
	if _, err := c.Encode(buf[:], ack, body[:]); err != ErrSession {
		t.Fatalf("ack without session: got %v want ErrSession", err)
	}
	c.SetSession(testSession)
	n, err := c.Encode(buf[:], ack, body[:])
	if err != nil {
		t.Fatalf("ack with session: %v", err)
	}
	c.ClearSession()
	if _, _, err := c.Decode(buf[:n], testSender); err != ErrSession {
		t.Fatalf("decode after ClearSession: got %v want ErrSession", err)
	}
}

func TestSessionKeySeparatesReports(t *testing.T) {
	a := newTestCodec(t)
	b, _ := NewCodec(testNet, 7, testKey) // same control key, different session
	other := testSession
	other[0] ^= 1
	b.SetSession(other)
	var buf [MaxDatagram]byte
	n := encodeReport(t, a, 1, buf[:])
	if _, _, err := b.Decode(buf[:n], testSender); err != ErrAuth {
		t.Fatalf("report under another session: got %v want ErrAuth", err)
	}
	// The control key alone (static schedule) must not open it either.
	if _, _, err := a.Decode(buf[:n], testSender); err != nil {
		t.Fatalf("report under its own session: %v", err)
	}
}

func TestDeriveSessionBindsInputs(t *testing.T) {
	c := newTestCodec(t)
	var pa, pc [PubKeySize]byte
	pa[0], pc[0] = 1, 2
	shared := []byte{9, 9, 9}
	base := c.DeriveSession(shared, testBoot, BootID{1}, &pa, &pc)
	if base == ([KeySize]byte{}) {
		t.Fatal("zero session key")
	}
	if c.DeriveSession([]byte{9, 9, 8}, testBoot, BootID{1}, &pa, &pc) == base {
		t.Fatal("session ignores the shared secret")
	}
	if c.DeriveSession(shared, testBoot, BootID{2}, &pa, &pc) == base {
		t.Fatal("session ignores the controller boot")
	}
	if c.DeriveSession(shared, testBoot, BootID{1}, &pc, &pa) == base {
		t.Fatal("session ignores which key is whose")
	}
	otherKey, _ := NewCodec(testNet, 7, append([]byte{1}, testKey[1:]...))
	if otherKey.DeriveSession(shared, testBoot, BootID{1}, &pa, &pc) == base {
		t.Fatal("session ignores the control key")
	}
}

func TestDecodeRejectsOtherVersions(t *testing.T) {
	c := newTestCodec(t)
	var buf [MaxDatagram]byte
	n, _ := c.Encode(buf[:], announceHeader(1, testBoot), testPub)
	h, _, err := c.Decode(buf[:n], testSender)
	if err != nil || h.MaxVersion != Version {
		t.Fatalf("v%d decode: %v (advertised %d)", Version, err, h.MaxVersion)
	}
	for _, v := range []byte{0, Version + 1} {
		d := append([]byte(nil), buf[:n]...)
		d[4] = v
		if _, _, err := c.Decode(d, testSender); err != ErrVersion {
			t.Fatalf("version %d: got %v want ErrVersion", v, err)
		}
	}
	// The advertised maximum is authenticated: raising it breaks the tag.
	d := append([]byte(nil), buf[:n]...)
	d[70]++
	if _, _, err := c.Decode(d, testSender); err != ErrAuth {
		t.Fatalf("tampered max version: got %v want ErrAuth", err)
	}
}

// A forged datagram with a made-up boot id must not evict the genuine peer's
// cached key: after it fails, the genuine stream still decodes without a
// rederivation (which would allocate).
func TestForgedBootDoesNotEvictCachedKey(t *testing.T) {
	c := newTestCodec(t)
	var good, forged [MaxDatagram]byte
	n := encodeReport(t, c, 1, good[:])
	if _, _, err := c.Decode(good[:n], testSender); err != nil {
		t.Fatal(err)
	}
	copy(forged[:], good[:n])
	forged[32] ^= 0xff // different boot id, so a different subkey
	if _, _, err := c.Decode(forged[:n], testSender); err != ErrAuth {
		t.Fatalf("forged boot: got %v want ErrAuth", err)
	}
	if got := testing.AllocsPerRun(50, func() {
		if _, _, err := c.Decode(good[:n], testSender); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Fatalf("genuine decode after a forgery allocates %.1f/op: cached key was evicted", got)
	}
}

func TestHandshakeBodiesRoundTrip(t *testing.T) {
	q := QueryBody{AgentBoot: testBoot, AgentSeq: 77}
	q.CtrlPub[5] = 9
	var gotQ QueryBody
	if err := ParseQuery(AppendQuery(nil, &q), &gotQ); err != nil || gotQ != q {
		t.Fatalf("query body: %v %+v", err, gotQ)
	}
	a := AckBody{AgentBoot: testBoot, ReportSeq: 12}
	var gotA AckBody
	if err := ParseAck(AppendAck(nil, &a), &gotA); err != nil || gotA != a {
		t.Fatalf("ack body: %v %+v", err, gotA)
	}
	if ParseQuery(make([]byte, QueryBodySize-1), &gotQ) != ErrBody || ParseAck(make([]byte, AckBodySize+1), &gotA) != ErrBody {
		t.Fatal("short/long handshake body accepted")
	}
}

func TestQueryRetriesLongBeforeTheChallengeExpires(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	if !c.QueryDue(testSender, t0) {
		t.Fatal("nothing outstanding: a query should be due")
	}
	if err := c.IssueChallenge(testSender, testChal, t0); err != nil {
		t.Fatal(err)
	}
	if c.QueryDue(testSender, t0.Add(RetryMin-time.Millisecond)) {
		t.Fatal("re-queried before RetryMin")
	}
	if !c.QueryDue(testSender, t0.Add(RetryMin)) {
		t.Fatal("a lost exchange must be retried after RetryMin, not after the full lease")
	}
	if !c.Pending(testSender, t0.Add(RetryAfter)) {
		t.Fatal("the challenge itself should still be valid for a late report")
	}
}

func TestRequeryBacksOffToRetryAfter(t *testing.T) {
	var c Controller
	at := time.Unix(1000, 0)
	// Each unanswered Query doubles the wait before the next, capped at RetryAfter.
	for i, want := range []time.Duration{RetryMin, 2 * RetryMin, 4 * RetryMin, 8 * RetryMin, RetryAfter, RetryAfter} {
		if err := c.IssueChallenge(testSender, ExchangeID{byte(i + 1)}, at); err != nil {
			t.Fatal(err)
		}
		if c.QueryDue(testSender, at.Add(want-time.Millisecond)) || !c.QueryDue(testSender, at.Add(want)) {
			t.Fatalf("query %d: retry wait is not %v", i, want)
		}
		at = at.Add(want)
	}
}

func TestCompletedExchangeWaitsQueryInterval(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	if err := c.IssueChallenge(testSender, testChal, t0); err != nil {
		t.Fatal(err)
	}
	h := Header{Type: Report, Network: testNet, Sender: testSender, Boot: testBoot, Exchange: testChal, Sequence: 1, LeaseSeconds: ReportLease, KeyID: 7}
	if err := c.AcceptReport(h, t0); err != nil {
		t.Fatal(err)
	}
	if c.QueryDue(testSender, t0.Add(QueryInterval-time.Millisecond)) || !c.QueryDue(testSender, t0.Add(QueryInterval)) {
		t.Fatal("after a completed exchange the next query is due one QueryInterval later")
	}
}

func TestAnnounceFreshness(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	boot2 := BootID{2}

	// First contact is unproven: probe it, and it gives a target to echo.
	if v, _ := c.ObserveAnnounce(announceHeader(1, testBoot), t0); v != VerdictProbe {
		t.Fatalf("first announce: got %v want probe", v)
	}
	if b, seq, probe, ok := c.Target(testSender, t0); !ok || !probe || b != testBoot || seq != 1 {
		t.Fatalf("target after first announce: %v %d %v %v", b, seq, probe, ok)
	}
	// A Report answering a challenge pins the boot.
	if err := c.IssueChallenge(testSender, testChal, t0); err != nil {
		t.Fatal(err)
	}
	if err := c.AcceptReport(reportHeader(2, testBoot, testChal), t0); err != nil {
		t.Fatal(err)
	}
	if _, _, probe, ok := c.Target(testSender, t0); !ok || probe {
		t.Fatal("boot should be pinned after an accepted report")
	}
	// Pinned boot: the sequence must advance; a recording is dropped.
	if v, err := c.ObserveAnnounce(announceHeader(3, testBoot), t0.Add(time.Second)); v != VerdictFresh || err != nil {
		t.Fatalf("newer announce: %v %v", v, err)
	}
	for _, seq := range []uint64{1, 3} {
		if v, err := c.ObserveAnnounce(announceHeader(seq, testBoot), t0.Add(2*time.Second)); v != VerdictDrop || err != ErrReplay {
			t.Fatalf("replayed announce seq %d: %v %v", seq, v, err)
		}
	}
	// Another boot is probed at once, never trusted.
	quiet := t0.Add(2 * time.Second)
	if v, _ := c.ObserveAnnounce(announceHeader(1, boot2), quiet); v != VerdictProbe {
		t.Fatalf("other boot: got %v want probe", v)
	}
	if b, _, probe, _ := c.Target(testSender, quiet); !probe || b != boot2 {
		t.Fatal("candidate boot not targeted")
	}
	if v, err := c.ObserveAnnounce(announceHeader(1, boot2), quiet.Add(time.Second)); v != VerdictDrop || err != ErrReplay {
		t.Fatalf("replayed candidate announce: %v %v", v, err)
	}
	// An unanswered candidate stops being probed and falls back to the pin.
	if b, _, probe, _ := c.Target(testSender, quiet.Add(candidateTTL+time.Second)); probe || b != testBoot {
		t.Fatal("expired candidate still targeted")
	}
	// A live Announce from the pinned boot cancels a candidate immediately.
	if v, _ := c.ObserveAnnounce(announceHeader(2, boot2), quiet.Add(2*time.Second)); v != VerdictProbe {
		t.Fatal("newer candidate announce should be probed")
	}
	if v, _ := c.ObserveAnnounce(announceHeader(4, testBoot), quiet.Add(3*time.Second)); v != VerdictFresh {
		t.Fatal("pinned boot announce should be fresh")
	}
	if _, _, probe, _ := c.Target(testSender, quiet.Add(3*time.Second)); probe {
		t.Fatal("candidate survived a fresh announce from the pinned boot")
	}
	// Once the agent really moves to boot2, boot 1 is retired for good.
	if v, _ := c.ObserveAnnounce(announceHeader(3, boot2), quiet.Add(4*time.Second)); v != VerdictProbe {
		t.Fatal("candidate should be probed again")
	}
	_ = c.IssueChallenge(testSender, testChal, quiet.Add(4*time.Second))
	if err := c.AcceptReport(reportHeader(4, boot2, testChal), quiet.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	if v, err := c.ObserveAnnounce(announceHeader(99, testBoot), quiet.Add(time.Hour)); v != VerdictDrop || err != ErrStale {
		t.Fatalf("retired boot: %v %v", v, err)
	}
}

func TestEncodeRefusesToReuseASequence(t *testing.T) {
	c := newTestCodec(t)
	var buf [MaxDatagram]byte
	if _, err := c.Encode(buf[:], announceHeader(5, testBoot), testPub); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []uint64{5, 4} {
		if _, err := c.Encode(buf[:], announceHeader(seq, testBoot), testPub); err != ErrSequence {
			t.Fatalf("seq %d after 5: got %v want ErrSequence", seq, err)
		}
	}
	if _, err := c.Encode(buf[:], announceHeader(6, testBoot), testPub); err != nil {
		t.Fatalf("seq 6 after 5: %v", err)
	}
	// A new boot is a new key, so its sequence starts over.
	if _, err := c.Encode(buf[:], announceHeader(1, BootID{2}), testPub); err != nil {
		t.Fatalf("seq 1 under a new boot: %v", err)
	}
}
