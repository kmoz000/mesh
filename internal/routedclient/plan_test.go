package routedclient

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

func fixture(now time.Time) Evidence {
	return Evidence{
		ObservedAt: now.Add(-time.Second), BackhaulThreeAddress: true,
		BackhaulAssociated: true, ExactPeerVerified: true,
		RelayClientGatewayPresent: true, RelayDHCPAuthorityVerified: true,
		RootExcludesRelayClientLAN: true,
		RootForwarding:             true, RelayForwarding: true,
		RelayLANToBackhaulAllowed: true, RelayBackhaulToLANAllowed: true,
		RootReturnPolicyAllowed: true, RootReturnRouteClear: true,
		RootLAN:         netip.MustParsePrefix("192.168.200.0/24"),
		RelayLAN:        netip.MustParsePrefix("192.168.201.0/24"),
		RelayManagement: netip.MustParsePrefix("192.168.200.0/24"),
		Backhaul:        netip.MustParsePrefix("10.98.98.0/30"),
		RootGateway:     netip.MustParseAddr("192.168.200.1"),
		RelayGateway:    netip.MustParseAddr("192.168.201.1"),
		RootBackhaul:    netip.MustParseAddr("10.98.98.1"),
		RelayBackhaul:   netip.MustParseAddr("10.98.98.2"),
		RootBackhaulIf:  "br-lan", RelayBackhaulIf: "wmbhsta0",
		RelayClientIf:   "br-client",
		RootDHCPServes:  netip.MustParsePrefix("192.168.200.0/24"),
		RelayDHCPServes: netip.MustParsePrefix("192.168.201.0/24"),
	}
}

func TestBuildDistinctSubnetRoutedFallback(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	e := fixture(now)
	p, err := Build(now, 3*time.Second, e)
	if err != nil || p.RootReturnPrefix != e.RelayLAN || p.RootReturnVia != e.RelayBackhaul ||
		p.RootReturnIf != "br-lan" || p.RelayGateway != e.RelayGateway {
		t.Fatalf("unexpected plan=%+v err=%v", p, err)
	}
	// The plan is independent of Wi-Fi generation, width, MLO and radio count;
	// it follows observed three-address forwarding properties only.
}

func TestBuildAllowsOverlappingManagementWithIsolatedClientPrefix(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	e := fixture(now)
	// Relay .200 management can remain while client DHCP/gateway use .201.
	if !overlaps(e.RootLAN, e.RelayManagement) {
		t.Fatal("fixture does not model shared management prefix")
	}
	if _, err := Build(now, 3*time.Second, e); err != nil {
		t.Fatalf("isolated client prefix rejected: %v", err)
	}
	e.RelayManagement = e.RelayLAN
	if _, err := Build(now, 3*time.Second, e); err == nil {
		t.Fatal("client prefix overlaps relay management prefix")
	}
}

func TestBuildRejectsOverlapStaleAndMissingDataPlaneProof(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	for name, edit := range map[string]func(*Evidence){
		"overlapping client LAN": func(e *Evidence) {
			e.RelayLAN = e.RootLAN
			e.RelayGateway = netip.MustParseAddr("192.168.200.2")
			e.RelayDHCPServes = e.RootLAN
		},
		"overlapping backhaul":        func(e *Evidence) { e.Backhaul = e.RelayLAN },
		"stale association":           func(e *Evidence) { e.ObservedAt = now.Add(-4 * time.Second) },
		"unverified peer":             func(e *Evidence) { e.ExactPeerVerified = false },
		"three address absent":        func(e *Evidence) { e.BackhaulThreeAddress = false },
		"forwarding sysctl off":       func(e *Evidence) { e.RelayForwarding = false },
		"outbound firewall reject":    func(e *Evidence) { e.RelayLANToBackhaulAllowed = false },
		"return firewall reject":      func(e *Evidence) { e.RelayBackhaulToLANAllowed = false },
		"root return policy unknown":  func(e *Evidence) { e.RootReturnPolicyAllowed = false },
		"conflicting root route":      func(e *Evidence) { e.RootReturnRouteClear = false },
		"same DHCP prefix":            func(e *Evidence) { e.RelayDHCPServes = e.RootLAN },
		"DHCP authority unknown":      func(e *Evidence) { e.RelayDHCPAuthorityVerified = false },
		"root may lease relay prefix": func(e *Evidence) { e.RootExcludesRelayClientLAN = false },
		"client gateway absent":       func(e *Evidence) { e.RelayClientGatewayPresent = false },
		"invalid gateway":             func(e *Evidence) { e.RelayGateway = netip.MustParseAddr("192.168.201.255") },
		"invalid interface":           func(e *Evidence) { e.RootBackhaulIf = "br lan" },
	} {
		t.Run(name, func(t *testing.T) {
			e := fixture(now)
			edit(&e)
			if p, err := Build(now, 3*time.Second, e); err == nil || p != (Plan{}) {
				t.Fatalf("unsafe plan accepted=%+v err=%v", p, err)
			}
		})
	}
}

func TestBuildRefusesSharedSubnetEvenWhenHostRouteCouldReachClient(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	e := fixture(now)
	e.RelayLAN = e.RootLAN
	e.RelayGateway = netip.MustParseAddr("192.168.200.2")
	e.RelayDHCPServes = e.RootLAN
	if _, err := Build(now, 3*time.Second, e); !errors.Is(err, ErrOverlappingLAN) {
		t.Fatalf("shared DHCP/client prefix was not explicitly refused: %v", err)
	}
}
