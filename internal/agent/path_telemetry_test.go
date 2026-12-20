package agent_test

import (
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type cachedPathSource struct {
	extras pathtelemetry.Extras
	calls  int
}

func (s *cachedPathSource) Snapshot(time.Time) (pathtelemetry.Extras, bool) {
	s.calls++
	return s.extras, true
}

func pathAgent(t *testing.T, id wmproto.NodeID, source agent.PathTelemetrySource, v3 bool) *agent.Agent {
	t.Helper()
	a, err := agent.New(agent.Config{Network: netID, Self: id, Controller: ctrlID,
		KeyID: 3, Key: key, Neighbors: fakeNeighbors{}, RNG: &seqReader{n: id[0]},
		ProtocolV3: v3, PathTelemetry: source})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func ownedExtras() pathtelemetry.Extras {
	var x pathtelemetry.Extras
	x.APBSS[0] = pathtelemetry.APBSS{BSSID: [6]byte{2, 3, 4, 5, 6, 7}, FrequencyMHz: 6595,
		SSID: "wmesh-bh", Security: pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true}}
	x.NumAPBSS = 1
	x.Candidates[0] = pathtelemetry.Candidate{BSSID: [6]byte{2, 3, 4, 5, 6, 8}, FrequencyMHz: 6595,
		SSID: "wmesh-bh", SignalDBm: -55, AgeMS: 1000}
	x.NumCandidates = 1
	return x
}

func TestPathTelemetryV3RoundTripAndV2Isolation(t *testing.T) {
	for _, v3 := range []bool{false, true} {
		c := newController(t)
		c.EnableProtocolV3()
		s := &cachedPathSource{extras: ownedExtras()}
		a := pathAgent(t, agentID, s, v3)
		now := time.Unix(6000, 0)
		prove(t, c, a, now)
		exchange(t, c, a, now)
		var nodes [1]controller.Node
		if c.Nodes(nodes[:]) != 1 {
			t.Fatal("missing node")
		}
		if v3 {
			if s.calls != 1 || !nodes[0].HasPathTelemetry || nodes[0].PathTelemetry.NumAPBSS != 1 ||
				nodes[0].PathTelemetry.NumCandidates != 1 || nodes[0].PathTelemetry.APBSS[0].Security.PMFKnown {
				t.Fatalf("lost typed telemetry or invented PMF: calls=%d node=%+v", s.calls, nodes[0])
			}
		} else if s.calls != 0 || nodes[0].HasPathTelemetry {
			t.Fatalf("v2 invoked source or stored extras: calls=%d node=%+v", s.calls, nodes[0])
		}
	}
}

func TestPathTelemetryRejectsInvalidSnapshotBeforeReport(t *testing.T) {
	c := newController(t)
	c.EnableProtocolV3()
	x := ownedExtras()
	x.Candidates[0].BSSID = x.APBSS[0].BSSID // same BSSID cannot be owned and unassociated
	a := pathAgent(t, agentID, &cachedPathSource{extras: x}, true)
	now := time.Unix(6000, 0)
	prove(t, c, a, now)
	var q, r [wmproto.MaxDatagram]byte
	n, err := c.BuildPinned(agentID, q[:], now)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := a.HandleInbound(q[:n], r[:], now); err != pathtelemetry.ErrInvalid || out != nil {
		t.Fatalf("invalid cached extras generated report: err=%v out=%v", err, out != nil)
	}
	var nodes [1]controller.Node
	if c.Nodes(nodes[:]) != 0 {
		t.Fatal("invalid snapshot reached controller state")
	}
}

func TestPathTelemetryRejectsDuplicateFreshAPOwner(t *testing.T) {
	c := newController(t)
	c.EnableProtocolV3()
	first := pathAgent(t, agentID, &cachedPathSource{extras: ownedExtras()}, true)
	now := time.Unix(6000, 0)
	prove(t, c, first, now)
	exchange(t, c, first, now)

	secondID := wmproto.NodeID{0xa2, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	if err := c.AddAgent(secondID, 3, key); err != nil {
		t.Fatal(err)
	}
	second := pathAgent(t, secondID, &cachedPathSource{extras: ownedExtras()}, true)
	prove(t, c, second, now)
	var q, r, ack [wmproto.MaxDatagram]byte
	qn, err := c.BuildPinned(secondID, q[:], now)
	if err != nil {
		t.Fatal(err)
	}
	report, err := second.HandleInbound(q[:qn], r[:], now)
	if err != nil || report == nil {
		t.Fatalf("second report: %v", err)
	}
	_, verdict, response, err := c.HandleInbound(report, ack[:], now)
	if err != controller.ErrDuplicate || verdict != wmproto.VerdictDrop || response != nil {
		t.Fatalf("duplicate ownership accepted: verdict=%v err=%v", verdict, err)
	}
	var nodes [2]controller.Node
	if n := c.Nodes(nodes[:]); n != 1 || nodes[0].ID != agentID {
		t.Fatalf("rejected report mutated nodes: n=%d", n)
	}
}
