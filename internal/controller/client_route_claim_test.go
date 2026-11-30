package controller

import (
	"net/netip"
	"testing"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func routeClaim() pathtelemetry.ClientRoute {
	return pathtelemetry.ClientRoute{Present: true,
		Prefix:   netip.MustParsePrefix("192.168.201.0/24"),
		Gateway:  netip.MustParseAddr("192.168.201.1"),
		ClientIf: "br-client", BackhaulIf: "wmbhsta0",
		DHCPGeneration: 4, LeaseGeneration: 9}
}

func TestClientRouteClaimRejectsDuplicateAndGenerationRollback(t *testing.T) {
	c := &Controller{}
	c.nodes[0] = nodeRecord{used: true, Node: Node{ID: wmproto.NodeID{1}, ClientRouteClaim: routeClaim()}}
	if err := c.checkClientRouteClaim(wmproto.NodeID{2}, routeClaim()); err != ErrDuplicate {
		t.Fatalf("duplicate prefix owner accepted: %v", err)
	}
	next := routeClaim()
	next.Prefix = netip.MustParsePrefix("192.168.201.128/25")
	next.Gateway = netip.MustParseAddr("192.168.201.129")
	if err := c.checkClientRouteClaim(wmproto.NodeID{2}, next); err != ErrDuplicate {
		t.Fatalf("overlapping prefix owner accepted: %v", err)
	}
	next = routeClaim()
	next.LeaseGeneration--
	if err := c.checkClientRouteClaim(wmproto.NodeID{1}, next); err != ErrDuplicate {
		t.Fatalf("lease rollback accepted: %v", err)
	}
	next = routeClaim()
	next.Prefix = netip.MustParsePrefix("192.168.202.0/24")
	next.Gateway = netip.MustParseAddr("192.168.202.1")
	if err := c.checkClientRouteClaim(wmproto.NodeID{1}, next); err != ErrDuplicate {
		t.Fatalf("same-generation prefix switch accepted: %v", err)
	}
	next.DHCPGeneration++
	next.LeaseGeneration++
	if err := c.checkClientRouteClaim(wmproto.NodeID{1}, next); err != ErrDuplicate {
		t.Fatalf("prefix switch without old-lease release accepted: %v", err)
	}
}
