package controller

import (
	"bytes"
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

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
	if _, _, err := c.BuildQuery(ctlAgent, buf[:], time.Unix(1, 0)); err != ErrUnknownAgent {
		t.Fatalf("unknown agent: got %v want ErrUnknownAgent", err)
	}
	// Configured but never heard from: there is no boot to address yet.
	_ = c.AddAgent(ctlAgent, 1, ctlKey)
	if _, _, err := c.BuildQuery(ctlAgent, buf[:], time.Unix(1, 0)); err != ErrNoContact {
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
