//go:build linux

package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

func TestSentQueryRepeatBudgetPreservesPrimaryDestination(t *testing.T) {
	primary := transport.Addr{MAC: [6]byte{2, 0, 0, 0, 0, 1}, Ifindex: 3}
	altA := transport.Addr{MAC: [6]byte{2, 0, 0, 0, 0, 2}, Ifindex: 3}
	altB := transport.Addr{MAC: [6]byte{2, 0, 0, 0, 0, 3}, Ifindex: 3}
	altC := transport.Addr{MAC: [6]byte{2, 0, 0, 0, 0, 4}, Ifindex: 3}
	q := &sentQuery{n: 56, to: primary}
	if q.allowRepeat(primary) || !q.allowRepeat(altA) || q.allowRepeat(altA) ||
		!q.allowRepeat(altB) || q.allowRepeat(altC) || q.to != primary {
		t.Fatalf("replay budget or primary changed: count=%d primary=%+v", q.altCount, q.to)
	}
	q.altCount = 0 // a freshly built Query resets the bounded allowance
	if !q.allowRepeat(altC) {
		t.Fatal("fresh Query did not allow one alternate destination")
	}
}

func TestCompleteReportExchangeCountsDuplicateAckOnce(t *testing.T) {
	var met ctrlMetrics
	met.ExchangesStarted = 1
	start := time.Unix(100, 0)
	var exchange [16]byte
	exchange[0] = 0x42
	ack := make([]byte, 56)
	ack[5] = byte(wmproto.Ack)
	copy(ack[40:56], exchange[:])

	if rttUS, ok := completeReportExchange(&met, &start, exchange, ack, start.Add(2*time.Millisecond)); !ok || rttUS != 2000 {
		t.Fatalf("first Ack: matched=%v rtt_us=%d", ok, rttUS)
	}
	if _, ok := completeReportExchange(&met, &start, exchange, ack, time.Unix(100, 0).Add(3*time.Millisecond)); ok {
		t.Fatal("duplicate Ack counted as another exchange")
	}
	if met.ExchangesComplete != 1 {
		t.Fatalf("completed=%d want 1", met.ExchangesComplete)
	}
}

func TestCompleteControllerExchangeCountsRepeatedReportOnce(t *testing.T) {
	var met ctrlMetrics
	met.ExchangesStarted = 1
	sender := wmproto.NodeID{0x39}
	start := time.Unix(200, 0)
	starts := map[wmproto.NodeID]int64{sender: start.UnixNano()}
	if !completeControllerExchange(&met, starts, sender, start.Add(3*time.Millisecond)) {
		t.Fatal("first Report did not complete pending exchange")
	}
	if completeControllerExchange(&met, starts, sender, start.Add(4*time.Millisecond)) {
		t.Fatal("repeated Report counted as another exchange")
	}
	if met.ExchangesComplete != 1 || len(starts) != 0 {
		t.Fatalf("completed=%d pending=%d, want 1 and 0", met.ExchangesComplete, len(starts))
	}
}
