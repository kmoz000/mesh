//go:build linux

package main

import (
	"time"

	"wantasticmesh/internal/backhaul"
)

// pathBackhaulReader obtains the current link for each read; recovery may
// replace or detach a link while the telemetry worker is running.
type pathBackhaulReader struct{ manager *backhaulManager }

func (r pathBackhaulReader) CachedCandidates(ssid string, maxAge time.Duration) ([]backhaul.Candidate, error) {
	if r.manager == nil {
		return nil, nil
	}
	r.manager.mu.Lock()
	link := r.manager.link
	r.manager.mu.Unlock()
	if link == nil {
		return nil, nil
	}
	return link.CachedCandidates(ssid, maxAge)
}

func pathAPSourcesFor(socks []hostapdSock, phyIndex func(string) (int, error)) []pathAPSource {
	var out []pathAPSource
	for _, sock := range socks {
		if len(out) == pathTelemetryMaxAPSources {
			break
		}
		idx, err := phyIndex(sock.iface)
		if err != nil || idx < 0 || idx > 255 {
			continue
		}
		out = append(out, pathAPSourceForSocket(uint8(idx), sock.path))
	}
	return out
}

func newRuntimePathTelemetryCache(manager *backhaulManager) *pathTelemetryCache {
	var stations []pathCandidateSource
	if manager != nil && manager.wanted() && manager.cfg.Phy >= 0 && manager.cfg.Phy <= 255 {
		stations = append(stations, pathCandidateSource{
			radio: uint8(manager.cfg.Phy), ssid: manager.cfg.SSID,
			reader: pathBackhaulReader{manager: manager},
		})
	}
	cache := newPathTelemetryCache(nil, stations)
	if manager != nil {
		cache.expectedSSID = manager.cfg.SSID
	}
	return cache
}

// startPathTelemetryWorker keeps socket reads off the packet loop. The worker
// rediscovers owned AP sockets each cycle, so a hostapd restart can recover.
// The returned function waits for the bounded in-progress refresh to finish.
func startPathTelemetryWorker(cache *pathTelemetryCache) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(pathTelemetryRefreshInterval)
		defer ticker.Stop()
		for {
			if cache.expectedSSID != "" {
				cache.SetAPSources(pathAPSourcesFor(discoverHostapdSockets(), backhaul.PhyIndexOf))
			}
			cache.Refresh(time.Now())
			select {
			case <-stop:
				return
			case req := <-cache.proofRequest:
				cache.refreshParentProof(req)
			case <-ticker.C:
			}
		}
	}()
	return func() { close(stop); <-done }
}
