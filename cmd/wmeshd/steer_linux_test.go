//go:build linux

package main

import (
	"net"
	"path/filepath"
	"strings"
	"testing"

	"wantasticmesh/internal/steering"
	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

func TestDispatchSteeringRejectsUnverifiedTargetBeforeSocket(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-hostapd")
	for _, req := range []steering.Request{
		{StaMAC: [6]byte{2, 3, 4, 5, 6, 7}},
		{StaMAC: [6]byte{2, 3, 4, 5, 6, 7}, Targets: []steering.Target{{BSSID: [6]byte{1, 2, 3, 4, 5, 6}, OperClass: 134, Channel: 129, PhyType: 15}}},
		{StaMAC: [6]byte{2, 3, 4, 5, 6, 7}, Targets: []steering.Target{{BSSID: [6]byte{2, 3, 4, 5, 6, 8}, OperClass: 0, Channel: 129, PhyType: 15}}},
	} {
		if err := dispatchSteering(missing, req); err == nil || !strings.Contains(err.Error(), "target") {
			t.Fatalf("unverified request accepted or reached socket: %v", err)
		}
	}
}

func stationReplySocket(t *testing.T, path, reply string) *net.UnixConn {
	t.Helper()
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		var buf [256]byte
		for {
			_, peer, err := conn.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			_, _ = conn.WriteToUnix([]byte(reply), peer)
		}
	}()
	return conn
}

func TestFindStationSocketAfterMissedConnectEvent(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "ap-a")
	found := filepath.Join(dir, "ap-z")
	a := stationReplySocket(t, missing, "FAIL\n")
	defer a.Close()
	z := stationReplySocket(t, found, "aa:bb:cc:dd:ee:ff\nflags=[AUTH][ASSOC]\n")
	defer z.Close()
	paths := map[string]string{"z": found, "a": missing}
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if path, ok := findStationSocket(paths, mac); !ok || path != found {
		t.Fatalf("findStationSocket=(%q,%v), want %q", path, ok, found)
	}
	other := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x01}
	if path, ok := findStationSocket(paths, other); ok || path != "" {
		t.Fatalf("accepted a different station: %q,%v", path, ok)
	}
}

func TestFindStationSocketRequiresAssociation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ap")
	conn := stationReplySocket(t, path, "aa:bb:cc:dd:ee:ff\nflags=[AUTH]\n")
	defer conn.Close()
	if got, ok := findStationSocket(map[string]string{"ap": path}, [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}); ok || got != "" {
		t.Fatalf("unassociated station accepted: %q, %v", got, ok)
	}
}

func TestFindSteeringStationPrefersObservedAssociatedMAC(t *testing.T) {
	dir := t.TempDir()
	observedMAC := [6]byte{0x02, 0x03, 0x7f, 0x12, 0x1b, 0x1b}
	legacyMAC := [6]byte{0x02, 0x03, 0x7f, 0x12, 0x83, 0x83}
	observedPath := filepath.Join(dir, "observed")
	legacyPath := filepath.Join(dir, "legacy")
	a := stationReplySocket(t, observedPath, "02:03:7f:12:1b:1b\nflags=[AUTH][ASSOC]\n")
	defer a.Close()
	b := stationReplySocket(t, legacyPath, "02:03:7f:12:83:83\nflags=[AUTH][ASSOC]\n")
	defer b.Close()
	var id wmproto.NodeID
	copy(id[:6], legacyMAC[:])
	paths := map[string]string{"observed": observedPath, "legacy": legacyPath}
	cache := map[[6]byte]string{}
	mac, path, ok := findSteeringStation(id, transport.Addr{MAC: observedMAC, Ifindex: 51}, true, cache, paths)
	if !ok || mac != observedMAC || path != observedPath || cache[observedMAC] != observedPath {
		t.Fatalf("observed selection=(%x,%q,%v), cache=%v", mac, path, ok, cache)
	}
}

func TestFindSteeringStationFallsBackOnlyToAssociatedPrefix(t *testing.T) {
	dir := t.TempDir()
	legacyMAC := [6]byte{0x02, 0x03, 0x7f, 0x12, 0x83, 0x83}
	path := filepath.Join(dir, "legacy")
	conn := stationReplySocket(t, path, "02:03:7f:12:83:83\nflags=[AUTH][ASSOC]\n")
	defer conn.Close()
	var id wmproto.NodeID
	copy(id[:6], legacyMAC[:])
	cache := map[[6]byte]string{}
	mac, got, ok := findSteeringStation(id, transport.Addr{MAC: [6]byte{0x02, 0x03, 0x7f, 0x12, 0x1b, 0x1b}, Ifindex: 51}, true, cache, map[string]string{"legacy": path})
	if !ok || mac != legacyMAC || got != path {
		t.Fatalf("fallback selection=(%x,%q,%v)", mac, got, ok)
	}
	var invalid wmproto.NodeID
	invalid[0] = 0x03 // multicast prefix cannot be a station
	if _, _, ok := findSteeringStation(invalid, transport.Addr{}, false, map[[6]byte]string{}, map[string]string{"legacy": path}); ok {
		t.Fatal("accepted multicast NodeID prefix")
	}
}
