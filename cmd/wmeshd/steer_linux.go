//go:build linux

package main

import (
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/steering"
	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

// findSteeringStation first tries the source MAC of this node's latest
// authenticated Report. On a direct AP/STA control path that is the actual
// associated station MAC, even when the node ID came from another interface.
// A candidate is usable only when hostapd confirms its association. The
// historical NodeID-prefix lookup remains a fallback for reports received
// through another interface or before an address was recorded.
func findSteeringStation(id wmproto.NodeID, observed transport.Addr, haveObserved bool,
	staSocket map[[6]byte]string, ifacePaths map[string]string) ([6]byte, string, bool) {
	valid := func(mac [6]byte) bool { return mac != ([6]byte{}) && mac[0]&1 == 0 }
	var candidates [2][6]byte
	n := 0
	if haveObserved && observed.Ifindex > 0 && valid(observed.MAC) {
		candidates[n] = observed.MAC
		n++
	}
	var legacy [6]byte
	copy(legacy[:], id[:6])
	if valid(legacy) && (n == 0 || legacy != candidates[0]) {
		candidates[n] = legacy
		n++
	}
	deadline := time.Now().Add(time.Second)
	for _, mac := range candidates[:n] {
		if sock, ok := staSocket[mac]; ok {
			return mac, sock, true
		}
		if sock, ok := findStationSocketBefore(ifacePaths, mac, deadline); ok {
			staSocket[mac] = sock
			return mac, sock, true
		}
	}
	return [6]byte{}, "", false
}

// findStationSocket recovers a station-to-BSS mapping after a hostapd restart
// or a connect event missed while the listener was reattaching. Each lookup
// has a bounded timeout and a deterministic socket order.
func findStationSocket(ifacePaths map[string]string, mac [6]byte) (string, bool) {
	return findStationSocketBefore(ifacePaths, mac, time.Now().Add(time.Second))
}

func findStationSocketBefore(ifacePaths map[string]string, mac [6]byte, deadline time.Time) (string, bool) {
	want := net.HardwareAddr(mac[:]).String()
	paths := make([]string, 0, len(ifacePaths))
	for _, path := range ifacePaths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		requestTimeout := 150 * time.Millisecond
		if remaining < requestTimeout {
			requestTimeout = remaining
		}
		conn, err := hostapd.Open(path)
		if err != nil {
			continue
		}
		reply, err := conn.Request("STA "+want, requestTimeout)
		conn.Close()
		if err != nil {
			continue
		}
		line, _, _ := strings.Cut(strings.TrimSpace(reply), "\n")
		if strings.EqualFold(strings.TrimSpace(line), want) && strings.Contains(reply, "[ASSOC]") {
			return path, true
		}
	}
	return "", false
}

// dispatchSteering sends a BSS_TM_REQ to the given station via the hostapd
// control socket at sock (the full path, e.g. /var/run/hostapd-wifi0/ath0).
// It opens a short-lived connection, issues the request, and closes.
func dispatchSteering(sock string, req steering.Request) error {
	// A targetless BTM request can move a station to an arbitrary BSS or leave
	// it disconnected. Runtime steering requires a verified destination; the
	// generic command encoder still supports targetless frames for tooling.
	if len(req.Targets) == 0 {
		return fmt.Errorf("steering: no verified target BSS")
	}
	for _, target := range req.Targets {
		if target.BSSID == ([6]byte{}) || target.BSSID[0]&1 != 0 ||
			target.OperClass == 0 || target.Channel == 0 || target.PhyType == 0 {
			return fmt.Errorf("steering: invalid target BSS")
		}
	}
	conn, err := hostapd.Open(sock)
	if err != nil {
		return fmt.Errorf("steering: open %s: %w", sock, err)
	}
	defer conn.Close()
	if err := steering.Steer(conn, req); err != nil {
		fmt.Fprintf(os.Stderr, "steering: steer via %s: %v\n", sock, err)
		return err
	}
	return nil
}
