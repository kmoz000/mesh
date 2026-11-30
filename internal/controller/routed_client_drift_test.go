package controller

import (
	"testing"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestCommittedRouteCanReportFailClosedWithdrawal(t *testing.T) {
	boot := wmproto.BootID{1}
	d := wmproto.RouteDirective{ID: 9, Phase: wmproto.RouteCommit, PlanHash: [16]byte{2},
		DHCPGeneration: 3, LeaseGeneration: 4}
	committed := pathtelemetry.RouteOutcome{Present: true, ID: d.ID, Phase: uint8(d.Phase),
		Status: pathtelemetry.RouteCommitted, PlanHash: d.PlanHash, DHCPGeneration: 3, LeaseGeneration: 4}
	c := &Controller{routeDirectives: true}
	cfg := &agentCfg{routeTxn: routeTxnState{active: true, directive: d, agentBoot: boot,
		lastIssuedReportSeq: 10, outcome: committed}}
	h := wmproto.Header{Boot: boot, Sequence: 11}
	rejected := committed
	rejected.Status = pathtelemetry.RouteRejected
	if err := c.checkRouteOutcome(cfg, h, rejected); err != nil {
		t.Fatalf("safety withdrawal was dropped: %v", err)
	}
	rejected.ID++
	if err := c.checkRouteOutcome(cfg, h, rejected); err == nil {
		t.Fatal("wrong transaction accepted")
	}
}
