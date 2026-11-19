package wmproto

import (
	"testing"
	"time"
)

func reportHeader(seq uint64, boot BootID, chal ExchangeID) Header {
	return Header{Type: Report, Network: testNet, Sender: testSender, Boot: boot, Exchange: chal, Sequence: seq, LeaseSeconds: ReportLease, KeyID: 7}
}

func TestExchangeHappyPath(t *testing.T) {
	var c Controller
	t0 := time.Unix(1000, 0)
	if err := c.IssueChallenge(testSender, testChal, t0); err != nil {
		t.Fatalf("IssueChallenge: %v", err)
	}
	if !c.Pending(testSender, t0) {
		t.Fatal("challenge should be pending")
	}
	if err := c.AcceptReport(reportHeader(1, testBoot, testChal), t0.Add(time.Second)); err != nil {
		t.Fatalf("AcceptReport: %v", err)
	}
	if c.Pending(testSender, t0) {
		t.Fatal("challenge should be consumed after accept")
	}
	if c.Count() != 1 {
		t.Fatalf("Count=%d want 1", c.Count())
	}
}

func TestExchangeReplayFailsAfterConsume(t *testing.T) {
	var c Controller
	t0 := time.Unix(2000, 0)
	_ = c.IssueChallenge(testSender, testChal, t0)
	h := reportHeader(1, testBoot, testChal)
	if err := c.AcceptReport(h, t0); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	if err := c.AcceptReport(h, t0.Add(time.Second)); err != ErrChallenge {
		t.Fatalf("replayed report: got %v want ErrChallenge", err)
	}
}

func TestExchangeWrongChallenge(t *testing.T) {
	var c Controller
	t0 := time.Unix(3000, 0)
	_ = c.IssueChallenge(testSender, testChal, t0)
	bad := testChal
	bad[0] ^= 0xff
	if err := c.AcceptReport(reportHeader(1, testBoot, bad), t0); err != ErrChallenge {
		t.Fatalf("wrong challenge: got %v want ErrChallenge", err)
	}
}

func TestExchangeNoPendingChallenge(t *testing.T) {
	var c Controller
	t0 := time.Unix(3500, 0)
	if err := c.AcceptReport(reportHeader(1, testBoot, testChal), t0); err != ErrChallenge {
		t.Fatalf("no challenge issued: got %v want ErrChallenge", err)
	}
}

func TestExchangeChallengeExpiry(t *testing.T) {
	var c Controller
	t0 := time.Unix(4000, 0)
	_ = c.IssueChallenge(testSender, testChal, t0)
	late := t0.Add(time.Duration(ReportLease)*time.Second + time.Second)
	if err := c.AcceptReport(reportHeader(1, testBoot, testChal), late); err != ErrChallenge {
		t.Fatalf("expired challenge: got %v want ErrChallenge", err)
	}
	if c.Pending(testSender, late) {
		t.Fatal("expired challenge should not read as pending")
	}
}

func TestExchangeSequenceWithinBoot(t *testing.T) {
	var c Controller
	t0 := time.Unix(5000, 0)
	// Accept seq 5.
	_ = c.IssueChallenge(testSender, testChal, t0)
	if err := c.AcceptReport(reportHeader(5, testBoot, testChal), t0); err != nil {
		t.Fatalf("accept seq 5: %v", err)
	}
	// Re-challenge, then a lower sequence in the same boot must be ErrReplay.
	chal2 := testChal
	chal2[0] = 0x11
	_ = c.IssueChallenge(testSender, chal2, t0.Add(time.Second))
	if err := c.AcceptReport(reportHeader(4, testBoot, chal2), t0.Add(2*time.Second)); err != ErrReplay {
		t.Fatalf("stale sequence: got %v want ErrReplay", err)
	}
	// Same sequence is also a replay.
	_ = c.IssueChallenge(testSender, chal2, t0.Add(3*time.Second))
	if err := c.AcceptReport(reportHeader(5, testBoot, chal2), t0.Add(4*time.Second)); err != ErrReplay {
		t.Fatalf("equal sequence: got %v want ErrReplay", err)
	}
}

func TestExchangeNewBootResetsSequence(t *testing.T) {
	var c Controller
	t0 := time.Unix(6000, 0)
	_ = c.IssueChallenge(testSender, testChal, t0)
	if err := c.AcceptReport(reportHeader(9, testBoot, testChal), t0); err != nil {
		t.Fatalf("accept seq 9: %v", err)
	}
	// A new boot id legitimately restarts from a low sequence.
	newBoot := testBoot
	newBoot[0] = 0x42
	chal2 := testChal
	chal2[0] = 0x22
	// It cannot answer a challenge issued to the boot it replaced.
	_ = c.IssueChallenge(testSender, chal2, t0.Add(time.Second))
	if err := c.AcceptReport(reportHeader(1, newBoot, chal2), t0.Add(time.Second)); err != ErrChallenge {
		t.Fatalf("new boot answering the old boot's challenge: got %v want ErrChallenge", err)
	}
	// It announces, is probed with a cookie, and echoes it: that pins it.
	h := Header{Type: Announce, Network: testNet, Sender: testSender, Boot: newBoot, Sequence: 1, KeyID: 7}
	if v, err := c.ObserveAnnounce(h, t0.Add(time.Second)); v != VerdictProbe || err != nil {
		t.Fatalf("new boot announce: %v %v", v, err)
	}
	h.Sequence, h.Exchange = 2, ExchangeID{0x33}
	if err := c.Pin(h, t0.Add(time.Second), t0.Add(2*time.Second)); err != nil {
		t.Fatalf("pin new boot: %v", err)
	}
	chal3 := testChal
	chal3[0] = 0x34
	_ = c.IssueChallenge(testSender, chal3, t0.Add(2*time.Second))
	if err := c.AcceptReport(reportHeader(1, newBoot, chal3), t0.Add(2*time.Second)); err != nil {
		t.Fatalf("new boot seq 1: %v", err)
	}
	// The boot it left is retired: its Reports are refused even for a live challenge.
	_ = c.IssueChallenge(testSender, chal2, t0.Add(3*time.Second))
	if err := c.AcceptReport(reportHeader(10, testBoot, chal2), t0.Add(3*time.Second)); err != ErrStale {
		t.Fatalf("retired boot report: got %v want ErrStale", err)
	}
}

func TestExchangeClockGuard(t *testing.T) {
	var c Controller
	t0 := time.Unix(7000, 0)
	_ = c.IssueChallenge(testSender, testChal, t0)
	if err := c.IssueChallenge(testSender, testChal, t0.Add(-time.Second)); err != ErrClock {
		t.Fatalf("backwards issue: got %v want ErrClock", err)
	}
	if err := c.AcceptReport(reportHeader(1, testBoot, testChal), t0.Add(-time.Second)); err != ErrClock {
		t.Fatalf("backwards accept: got %v want ErrClock", err)
	}
}

func TestExchangeRejectsNonReport(t *testing.T) {
	var c Controller
	if err := c.AcceptReport(Header{Type: Announce, Sender: testSender}, time.Unix(8000, 0)); err != ErrType {
		t.Fatalf("non-report: got %v want ErrType", err)
	}
}

func TestRequestQueryForcesQueryDue(t *testing.T) {
	var c Controller
	t0 := time.Unix(10000, 0)
	// Pin a boot so there is a target.
	if v, _ := c.ObserveAnnounce(announceHeader(1, testBoot), t0); v != VerdictProbe {
		t.Fatal(v)
	}
	cookie := ExchangeID{0xd0}
	if err := c.Pin(echoing(2, testBoot, cookie), t0, t0); err != nil {
		t.Fatal(err)
	}
	// Issue a challenge and answer it, completing the exchange.
	chal := ExchangeID{0xe0}
	if err := c.IssueChallenge(testSender, chal, t0); err != nil {
		t.Fatal(err)
	}
	if err := c.AcceptReport(reportHeader(3, testBoot, chal), t0.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	// 1 ms after: too soon for the next scheduled query.
	soon := t0.Add(2 * time.Millisecond)
	if c.QueryDue(testSender, soon) {
		t.Fatal("query should not be due before QueryInterval")
	}
	// RequestQuery forces it.
	c.RequestQuery(testSender)
	if !c.QueryDue(testSender, soon) {
		t.Fatal("RequestQuery must make QueryDue return true")
	}
	// IssueChallenge clears the urgent flag.
	chal2 := ExchangeID{0xe1}
	if err := c.IssueChallenge(testSender, chal2, soon); err != nil {
		t.Fatal(err)
	}
	if c.QueryDue(testSender, soon.Add(time.Millisecond)) {
		t.Fatal("IssueChallenge must clear the urgent flag")
	}
}

func TestRequestQueryWhilePendingOverridesBackoff(t *testing.T) {
	var c Controller
	t0 := time.Unix(11000, 0)
	// Pin a boot.
	if v, _ := c.ObserveAnnounce(announceHeader(1, testBoot), t0); v != VerdictProbe {
		t.Fatal(v)
	}
	if err := c.Pin(echoing(2, testBoot, ExchangeID{0xd1}), t0, t0); err != nil {
		t.Fatal(err)
	}
	// Issue a challenge — it stays unanswered (pending).
	if err := c.IssueChallenge(testSender, testChal, t0); err != nil {
		t.Fatal(err)
	}
	// Before RetryMin: normally not due.
	soon := t0.Add(time.Millisecond)
	if c.QueryDue(testSender, soon) {
		t.Fatal("should not be due before RetryMin")
	}
	// RequestQuery overrides the backoff.
	c.RequestQuery(testSender)
	if !c.QueryDue(testSender, soon) {
		t.Fatal("RequestQuery must override backoff")
	}
}

func TestRequestQueryNoopWithoutBoot(t *testing.T) {
	var c Controller
	// No boot pinned yet — RequestQuery is a no-op.
	c.RequestQuery(testSender)
	// QueryDue returns true for an unknown agent (the nil case), not because of RequestQuery.
	if !c.QueryDue(testSender, time.Unix(12000, 0)) {
		t.Fatal("unknown agent query should be due")
	}
}

func TestExchangeCapacityEviction(t *testing.T) {
	var c Controller
	base := time.Unix(9000, 0)
	// Fill all slots with distinct agents.
	for i := 0; i < MaxAgents; i++ {
		id := testSender
		id[0] = byte(i)
		id[1] = byte(i >> 8)
		if err := c.IssueChallenge(id, testChal, base.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatalf("fill %d: %v", i, err)
		}
	}
	if c.Count() != MaxAgents {
		t.Fatalf("Count=%d want %d", c.Count(), MaxAgents)
	}
	// One more agent must evict the oldest, keeping the table bounded.
	extra := testSender
	extra[0] = 0xff
	extra[2] = 0xff
	if err := c.IssueChallenge(extra, testChal, base.Add(time.Duration(MaxAgents)*time.Second)); err != nil {
		t.Fatalf("evicting issue: %v", err)
	}
	if c.Count() != MaxAgents {
		t.Fatalf("after eviction Count=%d want %d", c.Count(), MaxAgents)
	}
}
