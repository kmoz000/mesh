//go:build !linux

package main

import "wantasticmesh/internal/vendorie"

// injectVendorIE is a no-op on non-Linux platforms.
func injectVendorIE(_ byte, _ [8]byte, _ vendorie.Capabilities) int { return 0 }
