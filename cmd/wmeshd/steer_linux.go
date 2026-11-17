//go:build linux

package main

import (
	"fmt"
	"os"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/steering"
)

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
