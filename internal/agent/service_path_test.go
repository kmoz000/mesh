package agent_test

import (
	"net/netip"
	"testing"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestChallengedServicePathPolicyAndLocalExpiry(t *testing.T) {
	proof := pathtelemetry.ServicePath{Plan: [16]byte{7}, Source: netip.MustParseAddr("198.18.80.2"),
		Endpoint: netip.MustParseAddrPort("198.18.88.1:8080"), Interface: "sta-service", IfIndex: 9, MAC: [6]byte{2, 3, 4, 5, 6, 7}, Generation: 1, AgeMS: 40}
	policy := controller.ServicePathPolicy{Peer: agentID, Plan: proof.Plan, Source: proof.Source, Endpoint: proof.Endpoint, Interface: proof.Interface, IfIndex: proof.IfIndex, MAC: proof.MAC}
	for _, v3 := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "v3"}[v3], func(t *testing.T) {
			current := proof
			c := newController(t)
			c.EnableProtocolV3()
			unknown := policy
			unknown.Peer[0] ^= 0xff
			if c.EnableServicePathVerifier(unknown) == nil {
				t.Fatal("unenrolled peer accepted")
			}
			if err := c.EnableServicePathVerifier(policy); err != nil {
				t.Fatal(err)
			}
			a, err := agent.New(agent.Config{Network: netID, Self: agentID, Controller: ctrlID, KeyID: 3, Key: key, Neighbors: fakeNeighbors{}, RNG: &seqReader{n: agentID[0]}, ProtocolV3: v3,
				ServiceProof: func(time.Time) pathtelemetry.ServicePath { return current }})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Unix(7000, 0)
			prove(t, c, a, now)
			x := exchange(t, c, a, now)
			got, expiry, ok := c.VerifiedServicePath(now)
			if !v3 {
				if ok {
					t.Fatal("legacy report carried proof")
				}
				return
			}
			if !ok || got != proof || expiry != now.Add(960*time.Millisecond) {
				t.Fatalf("initial receipt: %+v %v %v", got, expiry, ok)
			}
			var ack [wmproto.MaxDatagram]byte
			c.HandleInbound(x.report, ack[:], now.Add(60*time.Millisecond))
			exchange(t, c, a, now.Add(100*time.Millisecond))
			if _, next, ok := c.VerifiedServicePath(now.Add(100 * time.Millisecond)); !ok || !next.Equal(expiry) {
				t.Fatal("repeated generation extended expiry")
			}
			if _, _, ok := c.VerifiedServicePath(expiry); ok {
				t.Fatal("stale proof")
			}
			current.Generation++
			current.IfIndex++
			exchange(t, c, a, now.Add(time.Second))
			if _, _, ok := c.VerifiedServicePath(now.Add(time.Second)); ok {
				t.Fatal("wrong interface admitted")
			}
			current.IfIndex--
			current.Generation--
			exchange(t, c, a, now.Add(2*time.Second))
			if _, _, ok := c.VerifiedServicePath(now.Add(2 * time.Second)); ok {
				t.Fatal("older generation regained admission")
			}
			current.Generation = 3
			exchange(t, c, a, now.Add(3*time.Second))
			if _, _, ok := c.VerifiedServicePath(now.Add(3 * time.Second)); !ok {
				t.Fatal("new matching generation missing")
			}
			current = pathtelemetry.ServicePath{}
			exchange(t, c, a, now.Add(3100*time.Millisecond))
			if _, _, ok := c.VerifiedServicePath(now.Add(3100 * time.Millisecond)); ok {
				t.Fatal("superseding empty report did not clear")
			}
		})
	}
}
