package controller

import (
	"errors"
	"net/netip"
	"time"

	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// ServicePathPolicy admits one enrolled reporter and one operator-pinned
// interface and service pair. Admission is read-only, never a route lease.
type ServicePathPolicy struct {
	Peer      wmproto.NodeID
	Plan      [16]byte
	Source    netip.Addr
	Endpoint  netip.AddrPort
	Interface string
	MAC       [6]byte
	IfIndex   uint32
}

type servicePathGate struct {
	policy ServicePathPolicy
	boot   wmproto.BootID
	high   uint64
	until  time.Time
	proof  pathtelemetry.ServicePath
}

func (c *Controller) EnableServicePathVerifier(p ServicePathPolicy) error {
	shape := pathtelemetry.ServicePath{Plan: p.Plan, Source: p.Source, Endpoint: p.Endpoint, Interface: p.Interface, MAC: p.MAC, IfIndex: p.IfIndex, Generation: 1}
	if c.servicePath != nil || c.findAgent(p.Peer) == nil || !shape.Valid() {
		return errors.New("invalid or unenrolled service-path policy")
	}
	c.servicePath = &servicePathGate{policy: p}
	return nil
}

// observe runs exclusively after accepting a report in the enrolled peer's
// authenticated boot/session and consuming a fresh, controller-issued challenge.
func (g *servicePathGate) observe(h wmproto.Header, p pathtelemetry.ServicePath, challengeAt, now time.Time) {
	if h.Sender != g.policy.Peer {
		return
	}
	if g.boot != h.Boot {
		g.boot = h.Boot
		g.high = 0
		g.until = time.Time{}
	}
	if p == (pathtelemetry.ServicePath{}) {
		g.until = time.Time{}
		return
	}
	if p.Generation < g.high {
		g.until = time.Time{}
		return
	}
	match := p.Valid() && p.Plan == g.policy.Plan && p.Source == g.policy.Source && p.Endpoint == g.policy.Endpoint &&
		p.Interface == g.policy.Interface && p.MAC == g.policy.MAC && p.IfIndex == g.policy.IfIndex
	if p.Generation == g.high {
		if !match {
			g.until = time.Time{}
		}
		return // A previously observed generation can never renew itself.
	}
	g.high = p.Generation
	g.until = time.Time{}
	if !match || challengeAt.IsZero() || challengeAt.After(now) {
		return
	}
	end := challengeAt.Add(pathtelemetry.ServicePathTTL - time.Duration(p.AgeMS)*time.Millisecond)
	if !now.Before(end) {
		return
	}
	g.proof = p
	g.until = end
}

// VerifiedServicePath returns the locally admitted claim until its conservative
// expiry. This does not verify return-gateway reachability or ownership.
func (c *Controller) VerifiedServicePath(now time.Time) (pathtelemetry.ServicePath, time.Time, bool) {
	g := c.servicePath
	if g == nil || g.until.IsZero() || !now.Before(g.until) {
		return pathtelemetry.ServicePath{}, time.Time{}, false
	}
	return g.proof, g.until, true
}
