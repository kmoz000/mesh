//go:build linux

package main

import (
	"net"
	"sync"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/wmproto"
)

const controllerPathRefresh = time.Second

type pathStationKey struct {
	node  wmproto.NodeID
	bssid [6]byte
}

// cachedRootParentProof keeps all hostapd I/O off the controller packet loop.
// A failed refresh replaces old positive evidence with an empty snapshot.
type cachedRootParentProof struct {
	mu       sync.Mutex
	root     wmproto.NodeID
	bindings map[wmproto.NodeID][6]byte
	can      map[[6]byte]time.Time
	seen     map[pathStationKey]time.Time
}

func (p *cachedRootParentProof) CanObserve(node, parent wmproto.NodeID, bssid [6]byte) bool {
	if p == nil || parent != p.root {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, bound := p.bindings[node]
	return bound && freshPathEvidenceAt(time.Now(), 3*time.Second, p.can[bssid])
}

func (p *cachedRootParentProof) Observe(node, parent wmproto.NodeID,
	bssid [6]byte, now time.Time) (time.Time, bool) {
	if p == nil || parent != p.root {
		return time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	at := p.seen[pathStationKey{node: node, bssid: bssid}]
	checkAt := now
	if at.After(now) && at.Sub(now) <= time.Second {
		checkAt = at
	}
	return at, freshPathEvidenceAt(checkAt, 3*time.Second, at)
}

func (p *cachedRootParentProof) refresh(local trustedRootPathAPs) {
	can := make(map[[6]byte]time.Time)
	seen := make(map[pathStationKey]time.Time)
	if local.Verified && freshPathEvidenceAt(time.Now(), 3*time.Second, local.ObservedAt) {
		byMAC := make(map[[6]byte]wmproto.NodeID, len(p.bindings))
		for id, mac := range p.bindings {
			byMAC[mac] = id
		}
		for _, ap := range local.APBSS {
			path, err := rootOwnedAPSocket(ap.BSSID)
			if err != nil {
				continue
			}
			conn, err := hostapd.Open(path)
			if err != nil {
				continue
			}
			identity, err := conn.ReadIdentity(300 * time.Millisecond)
			if err != nil || identity.BSSID != ap.BSSID {
				conn.Close()
				continue
			}
			can[ap.BSSID] = time.Now()
			stations, err := conn.Stations(300 * time.Millisecond)
			if err == nil {
				for _, station := range stations {
					parsed, e := net.ParseMAC(station)
					if e != nil || len(parsed) != 6 {
						continue
					}
					var mac [6]byte
					copy(mac[:], parsed)
					id, bound := byMAC[mac]
					if !bound {
						continue
					}
					detail, e := conn.Request("STA "+station, 300*time.Millisecond)
					if e == nil && authorizedStationFlags(detail) {
						seen[pathStationKey{node: id, bssid: ap.BSSID}] = time.Now()
					}
				}
			}
			conn.Close()
		}
	}
	p.mu.Lock()
	p.can, p.seen = can, seen
	p.mu.Unlock()
}

type rootPathEvidence struct {
	mu    sync.Mutex
	local trustedRootPathAPs
	proof *cachedRootParentProof
}

func (e *rootPathEvidence) snapshot() trustedRootPathAPs {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.local
	out.Radios = append([]wmproto.RadioRecord(nil), out.Radios...)
	out.APBSS = append([]pathtelemetry.APBSS(nil), out.APBSS...)
	return out
}

// startRootPathEvidence reads local owned AP and radio state in a separate
// worker. No hostapd or nl80211 query is made from the packet loop.
func startRootPathEvidence(root wmproto.NodeID,
	bindings map[wmproto.NodeID][6]byte) (*rootPathEvidence, func()) {
	e := &rootPathEvidence{proof: &cachedRootParentProof{root: root, bindings: bindings}}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		prober, err := radio.NewLinuxProber("/")
		if err == nil {
			defer prober.Close()
		} else {
			prober = nil
		}
		ticker := time.NewTicker(controllerPathRefresh)
		defer ticker.Stop()
		for {
			local := readTrustedRootPathAPs(prober)
			e.mu.Lock()
			e.local = local
			e.mu.Unlock()
			e.proof.refresh(local)
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return e, func() { close(stop); <-done }
}

func readTrustedRootPathAPs(prober *radio.LinuxProber) trustedRootPathAPs {
	var local trustedRootPathAPs
	if prober == nil {
		return local
	}
	caps, err := prober.Probe()
	if err != nil {
		return local
	}
	var apIndexes = make(map[uint8]bool)
	for _, sock := range discoverHostapdSockets() {
		if sock.iface != "wmbh0" && sock.iface != "wmbh1" {
			continue
		}
		if _, err := readOwnedAPConfig(sock.iface, sock.path, "/var/run", "/sys/class/net", 0); err != nil {
			continue
		}
		idx, err := backhaul.PhyIndexOf(sock.iface)
		if err != nil || idx < 0 || idx > 255 {
			continue
		}
		identity, err := pathAPSourceForSocket(uint8(idx), sock.path).read(300 * time.Millisecond)
		if err != nil {
			continue
		}
		at := time.Now()
		ap, ok := pathtelemetry.APFromReadback(identity, uint8(idx), at, 3*time.Second)
		if !ok {
			continue
		}
		local.APBSS = append(local.APBSS, ap)
		apIndexes[uint8(idx)] = true
	}
	if len(local.APBSS) == 0 {
		return trustedRootPathAPs{}
	}
	for i := range caps.Radios {
		if apIndexes[caps.Radios[i].Index] {
			caps.Radios[i].Backhaul = true
		}
	}
	src := radio.NewSource(caps)
	var records [wmproto.MaxRadios]wmproto.RadioRecord
	n := src.Radios(records[:], time.Now())
	local.Radios = append(local.Radios, records[:n]...)
	local.ObservedAt = time.Now()
	local.Verified = true
	return local
}

// observedAppliedParents uses fresh authenticated child backhaul records to
// construct a single-parent tree view. A child reporting two different BSSIDs
// is ambiguous and omitted. The agent trial independently checks its current
// STA BSSID before mutation; controller resolution uses parent-side proof.
func observedAppliedParents(root wmproto.NodeID, local trustedRootPathAPs,
	nodes []controller.Node, previous map[wmproto.NodeID]coord.AppliedParent,
	now time.Time, maxAge time.Duration) map[wmproto.NodeID]coord.AppliedParent {
	out := make(map[wmproto.NodeID]coord.AppliedParent, len(nodes))
	for id, old := range previous {
		if old.Verified && freshPathEvidenceAt(now, maxAge, old.SeenAt) {
			out[id] = old
		}
	}
	var roots [][6]byte
	for _, ap := range local.APBSS {
		roots = append(roots, ap.BSSID)
	}
	edges := pathEdgesFromReports(root, roots, nodes, now, maxAge)
	counts := make(map[wmproto.NodeID]int)
	for _, edge := range edges {
		counts[edge.From]++
	}
	for _, edge := range edges {
		if counts[edge.From] != 1 {
			delete(out, edge.From)
			continue
		}
		old := out[edge.From]
		at := old.SwitchedAt
		if old.Parent != (wmproto.NodeID{}) && old.Parent != edge.To {
			at = now
		}
		out[edge.From] = coord.AppliedParent{Parent: edge.To, SeenAt: edge.SeenAt,
			SwitchedAt: at, Verified: true}
	}
	return out
}

var _ parentSideReadback = (*cachedRootParentProof)(nil)
