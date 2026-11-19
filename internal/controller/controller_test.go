package controller

import (
	"bytes"
	"crypto/ecdh"
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

func ecdhX25519(seed []byte) (*ecdh.PrivateKey, error) {
	return ecdh.X25519().NewPrivateKey(seed)
}

var (
	ctlNet   = wmproto.NetworkID{1, 2, 3, 4, 5, 6, 7, 8}
	ctlSelf  = wmproto.NodeID{0xc0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}
	ctlAgent = wmproto.NodeID{0xa0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	ctlKey   = bytes.Repeat([]byte{0x7e}, wmproto.KeySize)
)

// seqReader yields distinct non-zero bytes so each challenge differs.
type seqReader struct{ n byte }

func (r *seqReader) Read(p []byte) (int, error) {
	for i := range p {
		r.n++
		p[i] = r.n
	}
	return len(p), nil
}

func TestNewValidation(t *testing.T) {
	if _, err := New(wmproto.NetworkID{}, ctlSelf, nil); err != ErrIdentity {
		t.Fatalf("empty network: got %v want ErrIdentity", err)
	}
	if _, err := New(ctlNet, wmproto.NodeID{}, nil); err != ErrIdentity {
		t.Fatalf("empty self: got %v want ErrIdentity", err)
	}
}

func TestAddAgentDuplicateAndCapacity(t *testing.T) {
	c, _ := New(ctlNet, ctlSelf, &seqReader{})
	if err := c.AddAgent(ctlAgent, 1, ctlKey); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := c.AddAgent(ctlAgent, 1, ctlKey); err != ErrDuplicate {
		t.Fatalf("duplicate: got %v want ErrDuplicate", err)
	}
	// Fill to capacity with distinct ids.
	c2, _ := New(ctlNet, ctlSelf, &seqReader{})
	for i := 0; i < MaxAgents; i++ {
		id := ctlAgent
		id[0] = byte(i)
		id[1] = byte(i >> 8)
		if err := c2.AddAgent(id, 1, ctlKey); err != nil {
			t.Fatalf("fill %d: %v", i, err)
		}
	}
	over := ctlAgent
	over[0], over[2] = 0xff, 0xff
	if err := c2.AddAgent(over, 1, ctlKey); err != ErrCapacity {
		t.Fatalf("over capacity: got %v want ErrCapacity", err)
	}
}

func TestBuildQueryUnknownAgent(t *testing.T) {
	c, _ := New(ctlNet, ctlSelf, &seqReader{})
	var buf [wmproto.MaxDatagram]byte
	if _, err := c.BuildPinned(ctlAgent, buf[:], time.Unix(1, 0)); err != ErrUnknownAgent {
		t.Fatalf("unknown agent: got %v want ErrUnknownAgent", err)
	}
	// Configured but never heard from: there is no boot to address yet.
	_ = c.AddAgent(ctlAgent, 1, ctlKey)
	if _, err := c.BuildPinned(ctlAgent, buf[:], time.Unix(1, 0)); err != ErrNoContact {
		t.Fatalf("silent agent: got %v want ErrNoContact", err)
	}
}

func TestHandleInboundUnknownAgent(t *testing.T) {
	c, _ := New(ctlNet, ctlSelf, &seqReader{})
	// A well-formed-length datagram whose sender is not configured.
	data := make([]byte, wmproto.HeaderSize+wmproto.TagSize)
	copy(data[16:32], ctlAgent[:])
	var ack [wmproto.MaxDatagram]byte
	if _, _, _, err := c.HandleInbound(data, ack[:], time.Unix(1, 0)); err != ErrUnknownAgent {
		t.Fatalf("unknown sender: got %v want ErrUnknownAgent", err)
	}
}

// TestUrgentAnnounceFlow verifies that an Announce with the Urgent flag
// makes NeedsQuery return true immediately after the inbound handler runs.
// The full crypto handshake (Announce → cookie → Pin → urgent Announce)
// is tested through HandleInbound.
func TestUrgentAnnounceFlow(t *testing.T) {
	c, err := New(ctlNet, ctlSelf, &seqReader{})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.AddAgent(ctlAgent, 1, ctlKey)
	agentCodec, _ := wmproto.NewCodec(ctlNet, 1, ctlKey)
	t0 := time.Unix(100, 0)

	// Generate a valid X25519 public key for the agent.
	agentPub := make([]byte, wmproto.PubKeySize)
	// The seqReader produces deterministic non-zero bytes; use 32 of them
	// as a valid curve25519 point (clamped by the library).
	agentPrivSeed := make([]byte, 32)
	(&seqReader{n: 200}).Read(agentPrivSeed)
	agentPriv, perr := (&seqReader{n: 200}).Read(agentPrivSeed)
	_ = agentPriv
	if perr != nil {
		t.Fatal(perr)
	}
	// Use crypto/ecdh to get a valid public key.
	ecPriv, ecErr := ecdhX25519(agentPrivSeed)
	if ecErr != nil {
		t.Fatal(ecErr)
	}
	copy(agentPub, ecPriv.PublicKey().Bytes())

	// 1. Agent sends Announce (seq 1); controller returns a cookie probe.
	var buf, ackBuf [wmproto.MaxDatagram]byte
	ann := wmproto.Header{Type: wmproto.Announce, Network: ctlNet, Sender: ctlAgent, Boot: wmproto.BootID{1}, Sequence: 1, KeyID: 1}
	n, _ := agentCodec.Encode(buf[:], ann, agentPub)
	_, v, probe, _ := c.HandleInbound(buf[:n], ackBuf[:], t0)
	if v != wmproto.VerdictProbe {
		t.Fatalf("first announce: want Probe, got %v", v)
	}
	if probe == nil {
		t.Fatal("expected a cookie probe reply")
	}
	// 2. Agent decodes the probe and echoes the cookie.
	probeH, _, _ := agentCodec.Decode(probe, ctlSelf)
	ann2 := wmproto.Header{Type: wmproto.Announce, Network: ctlNet, Sender: ctlAgent, Boot: wmproto.BootID{1}, Sequence: 2, Exchange: probeH.Exchange, KeyID: 1}
	n2, _ := agentCodec.Encode(buf[:], ann2, agentPub)
	_, v2, _, _ := c.HandleInbound(buf[:n2], ackBuf[:], t0.Add(time.Millisecond))
	if v2 != wmproto.VerdictPinned {
		t.Fatalf("cookie echo: want Pinned, got %v", v2)
	}
	// 3. Issue a Query so we have a challenge in the ring.
	var qBuf [wmproto.MaxDatagram]byte
	_, qerr := c.BuildPinned(ctlAgent, qBuf[:], t0.Add(2*time.Millisecond))
	if qerr != nil {
		t.Fatalf("BuildPinned: %v", qerr)
	}
	// NeedsQuery should be false immediately after issuing.
	if c.NeedsQuery(ctlAgent, t0.Add(3*time.Millisecond)) {
		t.Fatal("query just sent — NeedsQuery should be false")
	}
	// 4. Agent sends a non-urgent Announce echoing the challenge just issued.
	// Since we're in the same boot and already pinned, this should be Fresh.
	// But we need a challenge to echo — the agent picks up the Exchange from
	// the Query it received. Here we just send an Announce that names no
	// challenge (NudgeVerdict) to verify the urgent path.
	ann3 := wmproto.Header{Type: wmproto.Announce, Flags: wmproto.Urgent, Network: ctlNet, Sender: ctlAgent, Boot: wmproto.BootID{1}, Sequence: 3, KeyID: 1}
	n3, _ := agentCodec.Encode(buf[:], ann3, agentPub)
	_, v3, _, _ := c.HandleInbound(buf[:n3], ackBuf[:], t0.Add(4*time.Millisecond))
	if v3 != wmproto.VerdictNudge {
		t.Fatalf("urgent announce with no exchange: want Nudge, got %v", v3)
	}
	// NeedsQuery must now be true: the Urgent flag forced it.
	if !c.NeedsQuery(ctlAgent, t0.Add(5*time.Millisecond)) {
		t.Fatal("urgent Announce must force NeedsQuery to return true")
	}
}

func TestHandleInboundShortDatagram(t *testing.T) {
	c, _ := New(ctlNet, ctlSelf, &seqReader{})
	var ack [wmproto.MaxDatagram]byte
	if _, _, _, err := c.HandleInbound(make([]byte, 10), ack[:], time.Unix(1, 0)); err != wmproto.ErrLength {
		t.Fatalf("short datagram: got %v want ErrLength", err)
	}
}

// A datagram whose key id is not one configured for its sender is refused
// before any crypto runs.
func TestHandleInboundUnknownKeyID(t *testing.T) {
	c, _ := New(ctlNet, ctlSelf, &seqReader{})
	_ = c.AddAgent(ctlAgent, 1, ctlKey)
	data := make([]byte, wmproto.HeaderSize+wmproto.TagSize)
	copy(data[16:32], ctlAgent[:])
	data[69] = 9
	var ack [wmproto.MaxDatagram]byte
	if _, v, _, err := c.HandleInbound(data, ack[:], time.Unix(1, 0)); err != ErrUnknownAgent || v != wmproto.VerdictDrop {
		t.Fatalf("unknown key id: verdict=%v err=%v", v, err)
	}
}
