//go:build linux

package main

import (
	"fmt"
	"os"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/vendorie"
)

// injectVendorIE sets the WantasticMesh vendor IE on all discovered AP
// interfaces. Called once at startup after hostapd sockets are found.
// It returns the count of successful injections; failures are logged but
// do not abort the daemon.
func injectVendorIE(role byte, networkID [8]byte, caps vendorie.Capabilities) int {
	socks := discoverHostapdSockets()
	ok := 0
	for _, s := range socks {
		conn, err := hostapd.Open(s.path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vendor-ie: open %s: %v\n", s.iface, err)
			continue
		}
		if err := vendorie.Inject(conn, role, networkID, caps); err != nil {
			fmt.Fprintf(os.Stderr, "vendor-ie: inject %s: %v\n", s.iface, err)
			conn.Close()
			continue
		}
		conn.Close()
		ok++
	}
	return ok
}
