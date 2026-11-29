package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

var ErrClaimStore = errors.New("controller: client-prefix claim store unavailable or changed")
var ErrClaimRelease = errors.New("controller: client-prefix release lacks exact fresh absence proof")

// ClientClaim is durable prefix/lease ownership, independent of the evictable
// Node telemetry cache. An inactive record is a replay-blocking tombstone.
type ClientClaim struct {
	AgentID    wmproto.NodeID            `json:"agent_id"`
	Route      pathtelemetry.ClientRoute `json:"route"`
	Active     bool                      `json:"active"`
	AcceptedAt time.Time                 `json:"accepted_at"`
	ReleaseID  uint64                    `json:"release_id"`
}

type ClaimSnapshot struct {
	Schema     uint8             `json:"schema"`
	Controller wmproto.NodeID    `json:"controller"`
	Network    wmproto.NetworkID `json:"network"`
	Revision   uint64            `json:"revision"`
	Claims     []ClientClaim     `json:"claims"`
}

// ClaimStore must compare Revision atomically and durably save the next full
// snapshot before the controller acknowledges a changed authenticated claim.
type ClaimStore interface {
	Load() (ClaimSnapshot, bool, error)
	CompareAndSwap(expected ClaimSnapshot, next ClaimSnapshot) error
}

func sameClaimSnapshot(a, b ClaimSnapshot) bool {
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && bytes.Equal(x, y)
}

func cloneClaims(s ClaimSnapshot) ClaimSnapshot {
	s.Claims = append([]ClientClaim(nil), s.Claims...)
	return s
}

func claimOverlaps(a, b netip.Prefix) bool {
	return a.Contains(b.Addr()) || b.Contains(a.Addr())
}

func sameLeaseOwner(a, b pathtelemetry.ClientRoute) bool {
	return a.Prefix == b.Prefix && a.Gateway == b.Gateway &&
		a.ClientIf == b.ClientIf && a.BackhaulIf == b.BackhaulIf &&
		a.BackhaulIP == b.BackhaulIP && a.ParentBSSID == b.ParentBSSID
}

func (c *Controller) validateClaimSnapshot(s ClaimSnapshot) error {
	if s.Schema != 1 || s.Controller != c.self || s.Network != c.network ||
		s.Revision == 0 || len(s.Claims) > MaxAgents {
		return ErrClaimStore
	}
	for i, a := range s.Claims {
		if a.AgentID == (wmproto.NodeID{}) || c.findAgent(a.AgentID) == nil ||
			a.AcceptedAt.IsZero() || !a.Route.Present {
			return ErrClaimStore
		}
		if _, err := pathtelemetry.ClientRouteDigest(a.Route); err != nil {
			return ErrClaimStore
		}
		for j := 0; j < i; j++ {
			b := s.Claims[j]
			if a.AgentID == b.AgentID || a.Active && b.Active &&
				claimOverlaps(a.Route.Prefix, b.Route.Prefix) {
				return ErrClaimStore
			}
		}
	}
	return nil
}

// EnableClientClaimStore rebuilds all claims and tombstones before route
// directives can be armed. Call after AddAgent; a missing or corrupt ledger
// fails closed. The installed daemon currently does not call this.
func (c *Controller) EnableClientClaimStore(store ClaimStore) error {
	if c == nil || store == nil || c.claimStore != nil {
		return ErrClaimStore
	}
	s, exists, err := store.Load()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrClaimStore, err)
	}
	if !exists {
		s = ClaimSnapshot{Schema: 1, Controller: c.self, Network: c.network, Revision: 1}
		if err := store.CompareAndSwap(ClaimSnapshot{}, s); err != nil {
			return fmt.Errorf("%w: %v", ErrClaimStore, err)
		}
	}
	if err := c.validateClaimSnapshot(s); err != nil {
		return err
	}
	c.claimStore, c.claims = store, cloneClaims(s)
	return nil
}

func (c *Controller) claimIndex(id wmproto.NodeID) int {
	for i := range c.claims.Claims {
		if c.claims.Claims[i].AgentID == id {
			return i
		}
	}
	return -1
}

func (c *Controller) claimStoreCurrent() error {
	if c.claimStore == nil {
		return ErrClaimStore
	}
	got, exists, err := c.claimStore.Load()
	if err != nil || !exists || !sameClaimSnapshot(got, c.claims) {
		return ErrClaimStore
	}
	return nil
}

func (c *Controller) checkDurableClaim(id wmproto.NodeID, r pathtelemetry.ClientRoute) error {
	for _, old := range c.claims.Claims {
		if old.AgentID != id {
			if old.Active && claimOverlaps(old.Route.Prefix, r.Prefix) {
				return ErrDuplicate
			}
			continue
		}
		if old.Active {
			if !sameLeaseOwner(old.Route, r) ||
				r.DHCPGeneration < old.Route.DHCPGeneration ||
				r.LeaseGeneration < old.Route.LeaseGeneration {
				return ErrDuplicate
			}
		} else if r.DHCPGeneration <= old.Route.DHCPGeneration ||
			r.LeaseGeneration <= old.Route.LeaseGeneration {
			// Verified release permits a new prefix or parent only when both
			// generations advance. Old Reports remain rejected.
			return ErrDuplicate
		}
	}
	return nil
}

// persistClientClaim runs only after Report authentication/freshness. It does
// not write on unchanged reports, avoiding one flash write per control tick.
func (c *Controller) persistClientClaim(id wmproto.NodeID, r pathtelemetry.ClientRoute, now time.Time) error {
	if c.claimStore == nil || !r.Present {
		return nil
	}
	if err := c.claimStoreCurrent(); err != nil {
		return err
	}
	if err := c.checkDurableClaim(id, r); err != nil {
		return err
	}
	next := cloneClaims(c.claims)
	i := c.claimIndex(id)
	if i >= 0 {
		old := next.Claims[i]
		if old.Active && old.Route == r {
			return nil
		}
		// Age is a sampling property, not a durable ownership change.
		oldAge, newAge := old.Route, r
		oldAge.AgeMS, newAge.AgeMS = 0, 0
		if old.Active && oldAge == newAge {
			return nil
		}
		next.Claims[i] = ClientClaim{AgentID: id, Route: r, Active: true,
			AcceptedAt: now, ReleaseID: old.ReleaseID}
	} else {
		if len(next.Claims) >= MaxAgents {
			return ErrCapacity
		}
		next.Claims = append(next.Claims, ClientClaim{AgentID: id, Route: r,
			Active: true, AcceptedAt: now})
	}
	next.Revision++
	if err := c.claimStore.CompareAndSwap(c.claims, next); err != nil {
		return fmt.Errorf("%w: %v", ErrClaimStore, err)
	}
	c.claims = next
	return nil
}

type ClientClaimReleaseProof struct {
	AgentID               wmproto.NodeID
	Prefix                netip.Prefix
	DHCPGeneration        uint64
	LeaseGeneration       uint64
	ReleaseID             uint64
	ObservedAt            time.Time
	RootReturnRouteAbsent bool
	RelayRulesAbsent      bool
	RelayDHCPStopped      bool
	NoActiveLeases        bool
	RootDHCPExcludes      bool
	PeerIdentityVerified  bool
}

// ReleaseClientClaim requires fresh, independently gathered absence evidence.
// It never removes route/firewall objects; it only persists a tombstone. A
// subsequent claim from the same agent needs newer DHCP and lease generations.
func (c *Controller) ReleaseClientClaim(p ClientClaimReleaseProof, now time.Time) error {
	if c == nil || c.claimStore == nil || p.AgentID == (wmproto.NodeID{}) ||
		p.ObservedAt.IsZero() || !p.ObservedAt.After(time.Time{}) ||
		p.ObservedAt.After(now) || now.Sub(p.ObservedAt) > 3*time.Second ||
		!p.RootReturnRouteAbsent || !p.RelayRulesAbsent || !p.RelayDHCPStopped ||
		!p.NoActiveLeases || !p.RootDHCPExcludes || !p.PeerIdentityVerified {
		return ErrClaimRelease
	}
	if err := c.claimStoreCurrent(); err != nil {
		return err
	}
	i := c.claimIndex(p.AgentID)
	if i < 0 {
		return ErrClaimRelease
	}
	old := c.claims.Claims[i]
	if !old.Active || p.Prefix != old.Route.Prefix ||
		p.DHCPGeneration != old.Route.DHCPGeneration ||
		p.LeaseGeneration != old.Route.LeaseGeneration ||
		p.ReleaseID <= old.ReleaseID || !p.ObservedAt.After(old.AcceptedAt) {
		return ErrClaimRelease
	}
	next := cloneClaims(c.claims)
	next.Claims[i].Active = false
	next.Claims[i].ReleaseID = p.ReleaseID
	next.Revision++
	if err := c.claimStore.CompareAndSwap(c.claims, next); err != nil {
		return fmt.Errorf("%w: %v", ErrClaimStore, err)
	}
	c.claims = next
	if n := c.find(p.AgentID); n != nil {
		n.ClientRouteClaim = pathtelemetry.ClientRoute{}
	}
	return nil
}
