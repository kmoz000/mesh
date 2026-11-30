package wmproto

import (
	"net/netip"
	"testing"
)

func routeDirective() RouteDirective {
	return RouteDirective{ID: 11, Phase: RoutePrepare,
		ClientPrefix:   netip.MustParsePrefix("192.168.201.0/24"),
		ClientGateway:  netip.MustParseAddr("192.168.201.1"),
		DHCPGeneration: 4, LeaseGeneration: 9, PlanHash: [16]byte{1, 2, 3}, TrialSeconds: 10}
}

func TestRouteAckExtensionAndPhaseGate(t *testing.T) {
	d := routeDirective()
	a := AckBodyV3{AckBody: AckBody{AgentBoot: testBoot, ReportSeq: 7},
		HasRouteDirective: true, RouteDirective: d}
	body, err := AppendAckV3(nil, &a)
	if err != nil || len(body) != AckBodySizeV3Route {
		t.Fatalf("encode route extension: %v %d", err, len(body))
	}
	var parsed AckBodyV3
	if err := ParseAckV3(body, &parsed); err != nil || parsed != a {
		t.Fatalf("parse route extension: %+v %v", parsed, err)
	}
	h := Header{WireVersion: 3, Type: Ack, Boot: BootID{2}, Exchange: testChal}
	var gate RouteGate
	if got, err := gate.Accept(h, parsed, testBoot, 7, testChal); err != nil || got != d {
		t.Fatalf("prepare: %+v %v", got, err)
	}
	if _, err := gate.Accept(h, parsed, testBoot, 7, testChal); err != ErrReplay {
		t.Fatalf("replayed prepare: %v", err)
	}
	a.RouteDirective.Phase = RouteCommit
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != nil {
		t.Fatalf("commit: %v", err)
	}
	a.RouteDirective.Phase = RouteWithdraw
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != ErrReplay {
		t.Fatalf("replayed withdraw: %v", err)
	}
}

func TestRouteGateRejectsChangedLeaseAndEpoch(t *testing.T) {
	a := AckBodyV3{AckBody: AckBody{AgentBoot: testBoot, ReportSeq: 7},
		HasRouteDirective: true, RouteDirective: routeDirective()}
	h := Header{WireVersion: 3, Type: Ack, Boot: BootID{2}, Exchange: testChal}
	var gate RouteGate
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != nil {
		t.Fatal(err)
	}
	a.RouteDirective.Phase = RouteCommit
	a.RouteDirective.LeaseGeneration++
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != ErrReplay {
		t.Fatalf("changed lease accepted: %v", err)
	}
	a.RouteDirective.LeaseGeneration--
	h.Boot = BootID{3}
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != ErrStale {
		t.Fatalf("new controller boot accepted: %v", err)
	}
	h.Boot = BootID{2}
	h.Exchange = ExchangeID{9}
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != ErrStale {
		t.Fatalf("wrong exchange accepted: %v", err)
	}
}

func TestRouteAckExtensionAuthenticatedOnWire(t *testing.T) {
	a := AckBodyV3{AckBody: AckBody{AgentBoot: testBoot, ReportSeq: 7},
		HasRouteDirective: true, RouteDirective: routeDirective()}
	body, err := AppendAckV3(nil, &a)
	if err != nil {
		t.Fatal(err)
	}
	h := Header{Type: Ack, Network: testNet, Sender: testSender, Boot: BootID{2},
		Exchange: testChal, Sequence: 10, KeyID: 7}
	c := newTestCodec(t)
	var wire [MaxDatagram]byte
	n, err := c.EncodeV3(wire[:], h, body, MaxVersion)
	if err != nil {
		t.Fatal(err)
	}
	_, got, err := c.Decode(wire[:n], testSender)
	if err != nil {
		t.Fatal(err)
	}
	var parsed AckBodyV3
	if err := ParseAckV3(got, &parsed); err != nil || parsed != a {
		t.Fatalf("encrypted extension lost: %+v %v", parsed, err)
	}
	wire[n-1] ^= 1
	if _, _, err := c.Decode(wire[:n], testSender); err != ErrAuth {
		t.Fatalf("tampered route command accepted: %v", err)
	}
}
