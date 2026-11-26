package controller

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

// A captured Announce can be replayed over another L2 path while a Query is
// outstanding. The exchange must still classify it as a replay, regardless
// of where the frame arrived from; the daemon decides whether to resend the
// outstanding Query to the new source.
func TestRepeatedAnnounceDoesNotRefreshPendingExchange(t *testing.T) {
	c, err := New(ctlNet, ctlSelf, &seqReader{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddAgent(ctlAgent, 1, ctlKey); err != nil {
		t.Fatal(err)
	}
	agentCodec, err := wmproto.NewCodec(ctlNet, 1, ctlKey)
	if err != nil {
		t.Fatal(err)
	}
	var ann, reply, query [wmproto.MaxDatagram]byte
	boot := wmproto.BootID{1}
	pub := [wmproto.PubKeySize]byte{9}
	at := time.Unix(1000, 0)
	h := wmproto.Header{Type: wmproto.Announce, Network: ctlNet, Sender: ctlAgent, Boot: boot, Sequence: 1, KeyID: 1}
	n, err := agentCodec.Encode(ann[:], h, pub[:])
	if err != nil {
		t.Fatal(err)
	}
	_, verdict, probe, err := c.HandleInbound(ann[:n], reply[:], at)
	if err != nil || verdict != wmproto.VerdictProbe {
		t.Fatalf("initial Announce: verdict=%v err=%v", verdict, err)
	}
	probeHeader, _, err := agentCodec.Decode(probe, ctlSelf)
	if err != nil {
		t.Fatal(err)
	}
	h.Sequence, h.Exchange = 2, probeHeader.Exchange
	n, err = agentCodec.Encode(ann[:], h, pub[:])
	if err != nil {
		t.Fatal(err)
	}
	_, verdict, _, err = c.HandleInbound(ann[:n], reply[:], at.Add(time.Millisecond))
	if err != nil || verdict != wmproto.VerdictPinned {
		t.Fatalf("cookie echo: verdict=%v err=%v", verdict, err)
	}
	if _, err := c.BuildPinned(ctlAgent, query[:], at.Add(2*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if !c.Unanswered(ctlAgent) {
		t.Fatal("expected pending Query")
	}
	// These are the same encrypted bytes arriving again, potentially with
	// attacker-controlled packet source MACs on each delivery.
	for i := 0; i < 3; i++ {
		_, verdict, out, err := c.HandleInbound(ann[:n], reply[:], at.Add(time.Duration(i+3)*time.Millisecond))
		if verdict != wmproto.VerdictRepeat || err != wmproto.ErrReplay || out != nil {
			t.Fatalf("replay %d: verdict=%v err=%v out=%d", i, verdict, err, len(out))
		}
		if !c.Unanswered(ctlAgent) {
			t.Fatal("replay consumed the pending Query")
		}
	}
}
