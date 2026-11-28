package agent_test

import (
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/wmproto"
)

func newV3Agent(t *testing.T, enabled bool) *agent.Agent {
	t.Helper()
	ag, err := agent.New(agent.Config{
		Network: netID, Self: agentID, Controller: ctrlID,
		KeyID: 3, Key: key, Neighbors: fakeNeighbors{n: 1},
		RNG: &seqReader{n: 100}, ProtocolV3: enabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

func TestV3NegotiationMixedVersionsAndDefault(t *testing.T) {
	for _, tc := range []struct {
		name              string
		controller, agent bool
		wantReport        byte
	}{
		{"default v2", false, false, wmproto.Version},
		{"agent only", false, true, wmproto.Version},
		{"controller only", true, false, wmproto.Version},
		{"both opt in", true, true, wmproto.MaxVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newController(t)
			if tc.controller {
				c.EnableProtocolV3()
			}
			ag := newV3Agent(t, tc.agent)
			now := time.Unix(5000, 0)
			prove(t, c, ag, now)
			w := exchange(t, c, ag, now)
			if w.query[4] != wmproto.Version || w.report[4] != tc.wantReport || w.ack[4] != tc.wantReport {
				t.Fatalf("wire versions query/report/ack=%d/%d/%d, want 2/%d/%d",
					w.query[4], w.report[4], w.ack[4], tc.wantReport, tc.wantReport)
			}
			wantAgentCap, wantControllerCap := byte(wmproto.Version), byte(wmproto.Version)
			if tc.agent {
				wantAgentCap = wmproto.MaxVersion
			}
			if tc.controller {
				wantControllerCap = wmproto.MaxVersion
			}
			if w.query[70] != wantControllerCap || w.report[70] != tc.wantReport || w.ack[70] != tc.wantReport {
				t.Fatalf("capabilities query/report/ack=%d/%d/%d", w.query[70], w.report[70], w.ack[70])
			}
			var announce [wmproto.MaxDatagram]byte
			n, err := ag.Announce(announce[:], now.Add(time.Second))
			if err != nil || announce[4] != wmproto.Version || announce[70] != wantAgentCap || n == 0 {
				t.Fatalf("announce version/capability=%d/%d err=%v", announce[4], announce[70], err)
			}
			if _, err := ag.HandleInbound(w.ack, announce[:], now.Add(time.Second)); err != wmproto.ErrReplay {
				t.Fatalf("replayed ack accepted: %v", err)
			}
		})
	}
}
