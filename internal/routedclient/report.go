package routedclient

import (
	"sync"
	"time"

	"wantasticmesh/internal/pathtelemetry"
)

type ExtrasSource interface {
	Snapshot(time.Time) (pathtelemetry.Extras, bool)
}

// RelayReportCache merges independent client-prefix readbacks into v3 Reports.
// Refresh runs off the packet loop; Snapshot only copies memory. The Report
// becomes absent after three seconds, so stale cached assertions cannot arm a
// route transaction. Base telemetry remains available without route proof.
type RelayReportCache struct {
	base     ExtrasSource
	proof    ProofSource
	maxAge   time.Duration
	mu       sync.RWMutex
	client   pathtelemetry.ClientRoute
	observed time.Time
}

func NewRelayReportCache(base ExtrasSource, proof ProofSource, maxAge time.Duration) (*RelayReportCache, error) {
	if proof == nil || maxAge <= 0 || maxAge > 3*time.Second {
		return nil, ErrTransaction
	}
	return &RelayReportCache{base: base, proof: proof, maxAge: maxAge}, nil
}

func (c *RelayReportCache) Refresh(now time.Time) error {
	e, r, err := c.proof.Read(now)
	if err == nil {
		_, err = Build(now, c.maxAge, e)
		if err == nil && (r.Prefix != e.RelayLAN || r.Gateway != e.RelayGateway ||
			r.BackhaulIP != e.RelayBackhaul || r.ClientIf != e.RelayClientIf || r.BackhaulIf != e.RelayBackhaulIf ||
			r.Flags != pathtelemetry.RequiredClientRouteFlags) {
			err = ErrTransaction
		}
		if err == nil {
			_, err = pathtelemetry.ClientRouteDigest(r)
		}
	}
	c.mu.Lock()
	if err == nil {
		c.client, c.observed = r, now
	} else {
		c.client, c.observed = pathtelemetry.ClientRoute{}, time.Time{}
	}
	c.mu.Unlock()
	return err
}

func (c *RelayReportCache) Snapshot(now time.Time) (pathtelemetry.Extras, bool) {
	var out pathtelemetry.Extras
	if c.base != nil {
		out, _ = c.base.Snapshot(now)
	}
	out.ClientRoute = pathtelemetry.ClientRoute{} // only independent proof may populate this field
	c.mu.RLock()
	r, at := c.client, c.observed
	c.mu.RUnlock()
	if r.Present && !at.IsZero() && !at.After(now) && now.Sub(at) <= c.maxAge {
		age := now.Sub(at)/time.Millisecond + time.Duration(r.AgeMS)
		if age <= 3000 {
			r.AgeMS = uint16(age)
			out.ClientRoute = r
		}
	}
	return out, true
}
