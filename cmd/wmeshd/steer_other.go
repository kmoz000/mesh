//go:build !linux

package main

import "wantasticmesh/internal/steering"

// dispatchSteering cannot reach hostapd on non-Linux platforms; it reports
// that rather than claiming success.
func dispatchSteering(_ string, _ interface{}) error { return steering.ErrUnsupported }
