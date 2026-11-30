package main

import (
	"context"
	"os"
	"sync"
	"time"

	"wantasticmesh/internal/qsdk/peerstats"
)

type nativePeer struct {
	name  string
	index int
	mac   [6]byte
}
type nativeRateEntry struct {
	attempt time.Time
	rates   *peerstats.Rates
}
type nativeRates struct {
	mu      sync.Mutex
	busy    bool
	entries map[nativePeer]*nativeRateEntry
}

func (c *nativeRates) populate(rows []linkTelemetry) {
	if _, err := os.Stat("/usr/sbin/apstats"); err != nil {
		return
	}
	c.update(rows, time.Now(), func(p nativePeer) (peerstats.Rates, error) {
		return peerstats.Read(context.Background(), p.name, p.index, p.mac)
	})
}

// One asynchronous native query at a time keeps the status and control loop
// independent of driver latency. Rotate through current peers, oldest first.
func (c *nativeRates) update(rows []linkTelemetry, now time.Time, read func(nativePeer) (peerstats.Rates, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	current := make(map[nativePeer]*nativeRateEntry, len(rows))
	var next nativePeer
	var oldest *nativeRateEntry
	for i := range rows {
		r := &rows[i]
		p := nativePeer{r.Interface, r.Ifindex, r.Peer}
		if p.index <= 0 || p.name == "" {
			continue
		}
		e := current[p]
		if e == nil {
			e = c.entries[p]
			if e == nil {
				e = new(nativeRateEntry)
			}
			current[p] = e
		}
		if e.rates != nil && !e.rates.SampledAt.After(now) && now.Sub(e.rates.SampledAt) <= 10*time.Second {
			r.NativeRate = e.rates
		}
		if now.Sub(e.attempt) >= 5*time.Second && (oldest == nil || e.attempt.Before(oldest.attempt)) {
			next, oldest = p, e
		}
	}
	c.entries = current
	if c.busy || oldest == nil {
		return
	}
	oldest.attempt = now
	c.busy = true
	go func() {
		r, err := read(next)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.busy = false
		if c.entries[next] != oldest {
			return
		}
		if err != nil {
			oldest.rates = nil
			return
		}
		oldest.rates = &r
	}()
}
