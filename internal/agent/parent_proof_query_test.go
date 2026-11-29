package agent_test

import (
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

type queuedParentProof struct {
	challenge [16]byte
	bssid     [6]byte
	station   [6]byte
}

type parentProofSource struct {
	requests []queuedParentProof
	owner    [6]byte
}

func (s *parentProofSource) Snapshot(time.Time) (pathtelemetry.Extras, bool) {
	var e pathtelemetry.Extras
	e.NumAPBSS = 1
	e.APBSS[0] = pathtelemetry.APBSS{BSSID: s.owner, FrequencyMHz: 5955, SSID: "mesh"}
	return e, true
}

func (s *parentProofSource) QueueParentProof(challenge [16]byte, bssid, station [6]byte) bool {
	s.requests = append(s.requests, queuedParentProof{challenge, bssid, station})
	return true
}

func TestAuthenticatedV3QueryQueuesExactParentProofOffLoop(t *testing.T) {
	now := time.Unix(9000, 0)
	bssid, sta := [6]byte{2, 1, 2, 3, 4, 5}, [6]byte{2, 6, 7, 8, 9, 10}
	source := &parentProofSource{owner: bssid}
	c := newController(t)
	c.EnableProtocolV3()
	ag, err := agent.New(agent.Config{Network: netID, Self: agentID, Controller: ctrlID,
		KeyID: 3, Key: key, Neighbors: fakeNeighbors{n: 1}, PathTelemetry: source,
		ProtocolV3: true, RNG: &seqReader{n: 140}})
	if err != nil {
		t.Fatal(err)
	}
	prove(t, c, ag, now)
	var query, report [wmproto.MaxDatagram]byte
	if _, _, err := c.BuildParentProofQuery(agentID, bssid, sta, query[:], now); err == nil {
		t.Fatal("proof Query allowed before authenticated v3 Report")
	}
	exchange(t, c, ag, now)
	challenge, n, err := c.BuildParentProofQuery(agentID, bssid, sta, query[:], now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	out, err := ag.HandleInbound(query[:n], report[:], now.Add(time.Second))
	if err != nil || len(out) == 0 || len(source.requests) != 1 {
		t.Fatalf("fresh proof request missing: report=%d requests=%d err=%v", len(out), len(source.requests), err)
	}
	got := source.requests[0]
	if got.challenge != challenge || got.bssid != bssid || got.station != sta {
		t.Fatalf("wrong challenge request: %+v", got)
	}
}
