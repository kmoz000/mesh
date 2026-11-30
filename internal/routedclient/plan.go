// Package routedclient plans an isolated IPv4 client subnet behind a routed
// three-address backhaul. It never changes a live interface or route.
package routedclient

import (
	"errors"
	"net/netip"
	"regexp"
	"time"
)

var ifName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// Evidence must come from current, independently checked radio, address,
// forwarding and route readbacks. A desired configuration is not evidence.
type Evidence struct {
	ObservedAt                 time.Time
	BackhaulThreeAddress       bool
	BackhaulAssociated         bool
	ExactPeerVerified          bool
	RootForwarding             bool
	RelayForwarding            bool
	RelayLANToBackhaulAllowed  bool // policy authorizes scoped exception; not proof of installed rule
	RelayBackhaulToLANAllowed  bool // same admission for reverse direction
	RootReturnPolicyAllowed    bool
	RootReturnRouteClear       bool         // no existing route for RelayLAN owned by another path
	RootLAN                    netip.Prefix // root client prefix, not management aliases
	RelayLAN                   netip.Prefix // relay client prefix, not management aliases
	RelayManagement            netip.Prefix // optional; may overlap RootLAN but never RelayLAN
	RelayClientGatewayPresent  bool         // observed on RelayClientIf
	RelayDHCPAuthorityVerified bool         // exact client-facing scope and lease pool readback
	RootExcludesRelayClientLAN bool         // root DHCP/pool never allocates RelayLAN
	Backhaul                   netip.Prefix
	RootGateway                netip.Addr
	RelayGateway               netip.Addr
	RootBackhaul               netip.Addr
	RelayBackhaul              netip.Addr
	RootBackhaulIf             string
	RelayBackhaulIf            string
	RelayClientIf              string
	RootDHCPServes             netip.Prefix
	RelayDHCPServes            netip.Prefix
}

// Plan is the route and DHCP separation required for a 3-address fallback.
// It deliberately does not supply a shared L2 LAN or seamless client roam.
type Plan struct {
	RootReturnPrefix netip.Prefix
	RootReturnVia    netip.Addr
	RootReturnIf     string
	RelayClientLAN   netip.Prefix
	RelayGateway     netip.Addr
	RootGateway      netip.Addr
	RelayBackhaulIf  string
	RelayClientIf    string
}

var ErrUnqualified = errors.New("routedclient: fresh, non-overlapping three-address forwarding evidence required")
var ErrOverlappingLAN = errors.New("routedclient: shared client subnet requires authenticated lease and route ownership; routed fallback refused")

func Build(now time.Time, maxAge time.Duration, e Evidence) (Plan, error) {
	if now.IsZero() || maxAge <= 0 || e.ObservedAt.IsZero() || e.ObservedAt.After(now) ||
		now.Sub(e.ObservedAt) > maxAge || !e.BackhaulThreeAddress || !e.BackhaulAssociated ||
		!e.ExactPeerVerified || !e.RootForwarding || !e.RelayForwarding ||
		!e.RelayLANToBackhaulAllowed || !e.RelayBackhaulToLANAllowed ||
		!e.RootReturnPolicyAllowed ||
		!e.RelayClientGatewayPresent || !e.RelayDHCPAuthorityVerified ||
		!e.RootExcludesRelayClientLAN ||
		!e.RootReturnRouteClear || !ifName.MatchString(e.RootBackhaulIf) ||
		!ifName.MatchString(e.RelayBackhaulIf) || !ifName.MatchString(e.RelayClientIf) ||
		e.RelayClientIf == e.RelayBackhaulIf || !e.RootLAN.IsValid() ||
		!e.RelayLAN.IsValid() || !e.Backhaul.IsValid() ||
		!e.RootDHCPServes.IsValid() || !e.RelayDHCPServes.IsValid() {
		return Plan{}, ErrUnqualified
	}
	root, relay, bh := e.RootLAN.Masked(), e.RelayLAN.Masked(), e.Backhaul.Masked()
	if overlaps(root, relay) {
		// A /32 exception can make one stationary client reachable in a lab,
		// but shared DHCP pools can allocate the same address on both nodes.
		// Without authenticated lease ownership and atomic roam withdrawal,
		// this planner must not install a mobility route.
		return Plan{}, ErrOverlappingLAN
	}
	if e.RelayManagement.IsValid() && (!e.RelayManagement.Addr().Is4() ||
		overlaps(e.RelayManagement.Masked(), relay)) {
		return Plan{}, ErrUnqualified
	}
	if !validLAN(root, e.RootGateway) || !validLAN(relay, e.RelayGateway) ||
		!validLAN(bh, e.RootBackhaul) || !validLAN(bh, e.RelayBackhaul) ||
		e.RootGateway == e.RelayGateway || e.RootBackhaul == e.RelayBackhaul ||
		overlaps(root, bh) || overlaps(relay, bh) ||
		e.RootDHCPServes.Masked() != root || e.RelayDHCPServes.Masked() != relay {
		return Plan{}, ErrUnqualified
	}
	return Plan{RootReturnPrefix: relay, RootReturnVia: e.RelayBackhaul,
		RootReturnIf: e.RootBackhaulIf, RelayClientLAN: relay,
		RelayGateway: e.RelayGateway, RootGateway: e.RootGateway,
		RelayBackhaulIf: e.RelayBackhaulIf, RelayClientIf: e.RelayClientIf}, nil
}

func validLAN(prefix netip.Prefix, gateway netip.Addr) bool {
	return prefix.IsValid() && prefix.Addr().Is4() && prefix.Bits() >= 1 && prefix.Bits() <= 30 &&
		gateway.Is4() && gateway.IsGlobalUnicast() && prefix.Contains(gateway) && gateway != prefix.Addr() &&
		gateway != lastAddress(prefix)
}

func lastAddress(prefix netip.Prefix) netip.Addr {
	base := prefix.Masked().Addr().As4()
	mask := uint32(0xffffffff) >> prefix.Bits()
	u := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	u |= mask
	return netip.AddrFrom4([4]byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)})
}

func overlaps(a, b netip.Prefix) bool {
	return a.Contains(b.Addr()) || b.Contains(a.Addr())
}
