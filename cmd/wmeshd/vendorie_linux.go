//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/vendorie"
)

// injectVendorIE sets the WantasticMesh vendor IE on all discovered AP
// interfaces. Called once at startup after hostapd sockets are found.
// It returns the count of successful injections; failures are logged but
// do not abort the daemon.
func injectVendorIE(role byte, networkID [8]byte, caps vendorie.Capabilities) int {
	return len(injectVendorIEPaths(hostapdSocketPaths(), role, networkID, caps))
}

func hostapdSocketPaths() []string {
	socks := discoverHostapdSockets()
	paths := make([]string, 0, len(socks))
	for _, s := range socks {
		paths = append(paths, s.path)
	}
	return paths
}

// injectVendorIEPaths returns the paths whose current hostapd instance
// accepted the IE. The event hub calls it again only for newly opened APs.
func injectVendorIEPaths(paths []string, role byte, networkID [8]byte, caps vendorie.Capabilities) []string {
	var ok []string
	for _, path := range paths {
		conn, err := hostapd.Open(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vendor-ie: open %s: %v\n", filepath.Base(path), err)
			continue
		}
		if err := vendorie.Inject(conn, role, networkID, caps); err != nil {
			fmt.Fprintf(os.Stderr, "vendor-ie: inject %s: %v\n", filepath.Base(path), err)
			conn.Close()
			continue
		}
		conn.Close()
		ok = append(ok, path)
	}
	return ok
}
