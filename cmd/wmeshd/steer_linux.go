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
)

// findStationSocket recovers a station-to-BSS mapping after a hostapd restart
// or a connect event missed while the listener was reattaching. Each lookup
// has a bounded timeout and a deterministic socket order.
func findStationSocket(ifacePaths map[string]string, mac [6]byte) (string, bool) {
	want := net.HardwareAddr(mac[:]).String()
	paths := make([]string, 0, len(ifacePaths))
	for _, path := range ifacePaths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	deadline := time.Now().Add(time.Second)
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
		if strings.EqualFold(strings.TrimSpace(line), want) {
			return path, true
		}
	}
	return "", false
}

// dispatchSteering sends a BSS_TM_REQ to the given station via the hostapd
// control socket at sock (the full path, e.g. /var/run/hostapd-wifi0/ath0).
// It opens a short-lived connection, issues the request, and closes.
func dispatchSteering(sock string, req steering.Request) error {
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
