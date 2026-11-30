package main

import (
	"sort"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/wmproto"
)

// pathEdgesFromReports converts authenticated controller reports into advisory
// child-to-parent edges. "Verified" means a fresh authenticated report and
// unambiguous BSSID owner, not a proven end-to-end forwarding path. rootBSSIDs
// must come from a trusted local AP readback;
// a root Ethernet or NodeID prefix is not an AP identity. An agent radio MAC
// is accepted only when exactly one fresh node claims it. QSDK can use BSSIDs
// that differ from the physical radio MAC, so unresolved peers are omitted.
// Every edge costs one hop. RSSI, PHY rate and retries do not have a calibrated
// conversion to latency or forwarding capacity on T2.
func pathEdgesFromReports(root wmproto.NodeID, rootBSSIDs [][6]byte, nodes []controller.Node, now time.Time, maxAge time.Duration) []coord.PathEdge {
	if root == (wmproto.NodeID{}) || now.IsZero() || maxAge <= 0 {
		return nil
	}
	type owner struct {
		id        wmproto.NodeID
		ambiguous bool
	}
	owners := make(map[[6]byte]owner, len(rootBSSIDs)+len(nodes)*2)
	add := func(mac [6]byte, id wmproto.NodeID) {
		if !validPathMAC(mac) {
			return
		}
		old, found := owners[mac]
		if found && old.id != id {
			old.ambiguous = true
			owners[mac] = old
			return
		}
		if !found {
			owners[mac] = owner{id: id}
		}
	}
	for _, mac := range rootBSSIDs {
		add(mac, root)
	}
	for _, n := range nodes {
		if !freshPathReport(n, now, maxAge) || n.ID == root {
			continue
		}
		// A v3 AP record is the actual locally owned BSSID read from
		// hostapd. Physical radio MACs remain a fallback for v2 peers.
		if n.HasPathTelemetry {
			for i := 0; i < n.PathTelemetry.NumAPBSS && i < len(n.PathTelemetry.APBSS); i++ {
				add(n.PathTelemetry.APBSS[i].BSSID, n.ID)
			}
		}
		if !n.HasPathTelemetry {
			// Older peers do not report AP ownership. A v3 peer that does
			// report it must never gain an extra owner from its physical
			// radio MAC: a QSDK BSSID can differ from that MAC.
			for i := 0; i < n.NumRadios && i < len(n.Radios); i++ {
				add(n.Radios[i].MAC, n.ID)
			}
		}
	}

	seen := make(map[[2]wmproto.NodeID]bool)
	var edges []coord.PathEdge
	for _, n := range nodes {
		if !freshPathReport(n, now, maxAge) || n.ID == root {
			continue
		}
		for i := 0; i < n.NumLinks && i < len(n.Links); i++ {
			l := n.Links[i]
			observed := n.LastReport.Add(-time.Duration(l.AgeMs) * time.Millisecond)
			if !freshPathEvidenceAt(now, maxAge, observed) {
				continue
			}
			if l.Flags&(wmproto.LinkBackhaul|wmproto.LinkBidirectional) !=
				(wmproto.LinkBackhaul|wmproto.LinkBidirectional) ||
				l.Flags&wmproto.LinkApprox != 0 || l.Confidence < 200 ||
				!reportedBackhaulRadio(n, l.LocalRadio) {
				continue
			}
			peer, found := owners[l.Peer]
			if !found || peer.ambiguous || peer.id == n.ID {
				continue
			}
			pair := [2]wmproto.NodeID{n.ID, peer.id}
			if seen[pair] {
				continue
			}
			seen[pair] = true
			edges = append(edges, coord.PathEdge{
				From: n.ID, To: peer.id, Cost: 1,
				SeenAt: observed, Verified: true,
			})
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return pathIDLess(edges[i].From, edges[j].From)
		}
		return pathIDLess(edges[i].To, edges[j].To)
	})
	return edges
}

func freshPathReport(n controller.Node, now time.Time, maxAge time.Duration) bool {
	return n.ID != (wmproto.NodeID{}) && !n.Stale && !n.TelemetryStale &&
		!n.LastReport.IsZero() && !n.LastReport.After(now) &&
		now.Sub(n.LastReport) <= maxAge
}

func validPathMAC(mac [6]byte) bool {
	return mac != ([6]byte{}) && mac[0]&1 == 0
}

func reportedBackhaulRadio(n controller.Node, index uint8) bool {
	for i := 0; i < n.NumRadios && i < len(n.Radios); i++ {
		r := n.Radios[i]
		if r.Index == index && r.Flags&wmproto.RadioBackhaul != 0 {
			return true
		}
	}
	return false
}

func pathIDLess(a, b wmproto.NodeID) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}
