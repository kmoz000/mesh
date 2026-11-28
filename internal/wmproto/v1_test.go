package wmproto

import (
	"testing"
	"time"
)

func announceHeader(seq uint64, boot BootID) Header {
	return Header{Type: Announce, Network: testNet, Sender: testSender, Boot: boot, Sequence: seq, KeyID: 7}
}

// echoing returns an Announce header that names a challenge, as an agent's
// does once it has answered a Query.
func echoing(seq uint64, boot BootID, chal ExchangeID) Header {
	h := announceHeader(seq, boot)
	h.Exchange = chal
	return h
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
	for _, v := range []byte{0, MaxVersion + 1} {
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
	// The first re-queries follow at RetryMin; then each doubles the wait, capped at RetryAfter.
	for i, want := range []time.Duration{RetryMin, RetryMin, RetryMin, RetryMin, 2 * RetryMin, 4 * RetryMin, 8 * RetryMin, RetryAfter, RetryAfter} {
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
	cookie := ExchangeID{0xc0}

	// First contact is unproven: it draws a probe and leaves nothing pinned.
	if v, _ := c.ObserveAnnounce(announceHeader(1, testBoot), t0); v != VerdictProbe {
		t.Fatalf("first announce: got %v want probe", v)
	}
	if _, _, ok := c.PinnedTarget(testSender); ok {
		t.Fatal("an unproven announce pinned a boot")
	}
	// Echoing a cookie the caller verified pins the boot.
	if err := c.Pin(echoing(2, testBoot, cookie), t0, t0); err != nil {
		t.Fatal(err)
	}
	if b, seq, ok := c.PinnedTarget(testSender); !ok || b != testBoot || seq != 2 {
		t.Fatalf("pinned target: %v %d %v", b, seq, ok)
	}
	// Pinned boot: the sequence must advance; a recording is dropped.
	if v, err := c.ObserveAnnounce(echoing(3, testBoot, cookie), t0.Add(time.Second)); v != VerdictFresh || err != nil {
		t.Fatalf("newer announce: %v %v", v, err)
	}
	// An older one is dropped; another copy of the newest is a repeat, which
	// refreshes nothing either.
	if v, err := c.ObserveAnnounce(announceHeader(1, testBoot), t0.Add(2*time.Second)); v != VerdictDrop || err != ErrReplay {
		t.Fatalf("replayed announce seq 1: %v %v", v, err)
	}
	if v, err := c.ObserveAnnounce(announceHeader(3, testBoot), t0.Add(2*time.Second)); v != VerdictRepeat || err != ErrReplay {
		t.Fatalf("repeated announce seq 3: %v %v", v, err)
	}
	// Another boot is only ever probed, however often it announces, and
	// leaves the pinned boot where it is.
	quiet := t0.Add(2 * time.Second)
	for i := 0; i < 3; i++ {
		if v, _ := c.ObserveAnnounce(announceHeader(1, boot2), quiet); v != VerdictProbe {
			t.Fatalf("other boot: got %v want probe", v)
		}
	}
	if b, _, _ := c.PinnedTarget(testSender); b != testBoot {
		t.Fatal("an unproven boot displaced the pinned one")
	}
	// It cannot take the pin with a cookie issued before the pinned boot last
	// proved it was alive...
	later := ExchangeID{0x44}
	_ = c.IssueChallenge(testSender, later, quiet.Add(time.Second))
	if v, _ := c.ObserveAnnounce(echoing(5, testBoot, later), quiet.Add(time.Second)); v != VerdictFresh {
		t.Fatal("pinned boot announce should be fresh")
	}
	if err := c.Pin(echoing(2, boot2, ExchangeID{0xc1}), quiet, quiet.Add(time.Second)); err != ErrChallenge {
		t.Fatalf("cookie older than the pinned boot's last proof: got %v want ErrChallenge", err)
	}
	// ...only with one issued after it.
	if err := c.Pin(echoing(3, boot2, ExchangeID{0xc2}), quiet.Add(2*time.Second), quiet.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	// The boot it replaced is retired for good.
	if v, err := c.ObserveAnnounce(announceHeader(99, testBoot), quiet.Add(time.Hour)); v != VerdictDrop || err != ErrStale {
		t.Fatalf("retired boot: %v %v", v, err)
	}
	if err := c.Pin(echoing(100, testBoot, ExchangeID{0xc3}), quiet.Add(time.Hour), quiet.Add(time.Hour)); err != ErrStale {
		t.Fatalf("retired boot pin: %v", err)
	}
}

func TestAnnounceIsDatedByTheChallengeItEchoes(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	chal2 := ExchangeID{2}
	_, _ = c.ObserveAnnounce(announceHeader(1, testBoot), t0)
	_ = c.IssueChallenge(testSender, testChal, t0)
	if at, err := c.AcceptReportAt(reportHeader(2, testBoot, testChal), t0.Add(time.Second)); err != nil || !at.Equal(t0) {
		t.Fatalf("a report vouches for its challenge's issue time: %v %v", at, err)
	}
	_ = c.IssueChallenge(testSender, chal2, t0.Add(2*time.Second))

	// Held back for an hour, an Announce still only vouches for the moment
	// the challenge it names was issued.
	late := t0.Add(time.Hour)
	v, at, err := c.ObserveAnnounceAt(echoing(3, testBoot, chal2), late)
	if v != VerdictFresh || err != nil || !at.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("withheld announce: verdict %v at %v err %v", v, at, err)
	}
	// One that names no challenge, or one the controller never issued, dates
	// nothing: it is only a reason to query now.
	for i, h := range []Header{announceHeader(4, testBoot), echoing(5, testBoot, ExchangeID{0xee})} {
		if v, at, err := c.ObserveAnnounceAt(h, late); v != VerdictNudge || err != nil || !at.IsZero() {
			t.Fatalf("undated announce %d: verdict %v at %v err %v", i, v, at, err)
		}
	}
	// An in-order Announce shows the agent is reachable, so a pending Query is
	// retried at RetryMin again rather than at the backed-off wait.
	if !c.QueryDue(testSender, late.Add(RetryMin)) {
		t.Fatal("an in-order announce should reset the re-query backoff")
	}
}

func TestUnprovenBootsLeaveNoState(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	if err := c.Pin(echoing(1, testBoot, testChal), t0, t0); err != nil {
		t.Fatal(err)
	}
	// A long flood of recorded Announces from many boots the controller never
	// pinned, far faster than the exchange runs.
	at := t0
	for i := 0; i < 1000; i++ {
		at = t0.Add(time.Duration(i) * 10 * time.Millisecond)
		if v, _ := c.ObserveAnnounce(announceHeader(uint64(i+1), BootID{0xd0, byte(i % 50)}), at); v != VerdictProbe {
			t.Fatalf("recorded announce %d: verdict %v", i, v)
		}
	}
	// The pinned boot's exchange never noticed: its Query is due on schedule,
	// to the pinned boot, and its Report is accepted.
	if b, _, ok := c.PinnedTarget(testSender); !ok || b != testBoot {
		t.Fatal("pinned target lost during a flood")
	}
	if !c.QueryDue(testSender, at) {
		t.Fatal("pinned Query not due after a flood")
	}
	chal := ExchangeID{0xc1}
	_ = c.IssueChallenge(testSender, chal, at)
	if got, err := c.AcceptReportAt(reportHeader(3, testBoot, chal), at); err != nil || !got.Equal(at) {
		t.Fatalf("pinned report during a flood: %v %v", got, err)
	}
}

func TestReportOvertakenByAnAnnounceStillCounts(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	_ = c.Pin(echoing(2, testBoot, testChal), t0, t0)
	// Query -> Report (seq 3) is delayed; the agent's next Announce (seq 4)
	// and three re-queries arrive first.
	slow := ExchangeID{0x51}
	_ = c.IssueChallenge(testSender, slow, t0.Add(2*time.Second))
	if v, _ := c.ObserveAnnounce(echoing(4, testBoot, slow), t0.Add(2500*time.Millisecond)); v != VerdictFresh {
		t.Fatalf("echoing announce: %v", v)
	}
	if !c.Unanswered(testSender) {
		t.Fatal("an echo dates liveness but must leave the challenge answerable")
	}
	for i := 0; i < 3; i++ {
		_ = c.IssueChallenge(testSender, ExchangeID{0x60, byte(i)}, t0.Add(time.Duration(3+i)*time.Second))
	}
	if at, err := c.AcceptReportAt(reportHeader(3, testBoot, slow), t0.Add(6*time.Second)); err != nil || !at.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("slow report: %v %v", at, err)
	}
	// It is still one-shot, and it spent nothing issued after it.
	if err := c.AcceptReport(reportHeader(5, testBoot, slow), t0.Add(6*time.Second)); err != ErrChallenge {
		t.Fatalf("second answer to one challenge: %v", err)
	}
	if err := c.AcceptReport(reportHeader(6, testBoot, ExchangeID{0x60, 2}), t0.Add(6*time.Second)); err != nil {
		t.Fatalf("answer to the newest challenge: %v", err)
	}
	// A Report answering an older challenge than one already answered is spent.
	if err := c.AcceptReport(reportHeader(7, testBoot, ExchangeID{0x60, 0}), t0.Add(6*time.Second)); err != ErrChallenge {
		t.Fatalf("answer to a challenge older than an answered one: %v", err)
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
