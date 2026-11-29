package pathtelemetry

import (
	"net/netip"
	"testing"
)

func clientRouteFixture() ClientRoute {
	return ClientRoute{Present: true, Prefix: netip.MustParsePrefix("192.168.201.0/24"),
		Gateway: netip.MustParseAddr("192.168.201.1"), BackhaulIP: netip.MustParseAddr("10.98.98.2"),
		ClientIf: "br-client", BackhaulIf: "wmbhsta0", ParentBSSID: [6]byte{2, 3, 4, 5, 6, 7},
		DHCPGeneration: 4, LeaseGeneration: 9, AgeMS: 15, Flags: RequiredClientRouteFlags}
}

func TestClientRouteTLVRoundTripAndStrictProof(t *testing.T) {
	e := Extras{ClientRoute: clientRouteFixture(), RouteOutcome: RouteOutcome{Present: true,
		ID: 7, Phase: 1, Status: RoutePrepared, PlanHash: [16]byte{1},
		DHCPGeneration: 4, LeaseGeneration: 9}}
	raw, err := Append(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	var got Extras
	if err := Parse(raw, &got); err != nil || got.ClientRoute != e.ClientRoute || got.RouteOutcome != e.RouteOutcome {
		t.Fatalf("route report mismatch=%+v err=%v", got.ClientRoute, err)
	}
	for name, edit := range map[string]func(*ClientRoute){
		"unknown DHCP authority": func(r *ClientRoute) { r.Flags &^= ClientDHCPExclusive },
		"zero lease generation":  func(r *ClientRoute) { r.LeaseGeneration = 0 },
		"stale":                  func(r *ClientRoute) { r.AgeMS = 3001 },
		"shared interface":       func(r *ClientRoute) { r.ClientIf = r.BackhaulIf },
		"host prefix":            func(r *ClientRoute) { r.Prefix = netip.MustParsePrefix("192.168.201.2/24") },
	} {
		t.Run(name, func(t *testing.T) {
			bad := e
			edit(&bad.ClientRoute)
			if _, err := Append(nil, bad); err != ErrInvalid {
				t.Fatalf("invalid report accepted: %v", err)
			}
		})
	}
	raw = append(raw, raw...)
	if err := Parse(raw, &got); err != ErrInvalid {
		t.Fatalf("duplicate route evidence accepted: %v", err)
	}
}

func TestClientRouteDigestBindsGenerationButNotSampleAge(t *testing.T) {
	r := clientRouteFixture()
	a, err := ClientRouteDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	r.AgeMS = 2900
	b, err := ClientRouteDigest(r)
	if err != nil || a != b {
		t.Fatalf("age changed transaction identity: %v", err)
	}
	r.LeaseGeneration++
	c, err := ClientRouteDigest(r)
	if err != nil || c == a {
		t.Fatalf("lease change did not change identity: %v", err)
	}
}
