//go:build linux

package main

import (
	"errors"
	"os"

	"wantasticmesh/internal/uplink"
)

// newUplinkManagerFromEnv activates bridge failover only when explicitly
// configured. MLO is excluded until its 4-address forwarding is proven on T2.
func newUplinkManagerFromEnv(backhaul *backhaulManager) (*uplink.Manager, error) {
	if os.Getenv("WMESH_UPLINK_FAILOVER") != "1" {
		return nil, nil
	}
	if backhaul == nil || !backhaul.wanted() || !backhaul.cfg.FourAddr || backhaul.mlo.wanted() {
		return nil, errors.New("uplink failover requires single-link backhaul_ssid and backhaul_4addr=1; MLO is unsupported")
	}
	return uplink.New(uplink.Config{
		Bridge:            os.Getenv("WMESH_UPLINK_BRIDGE"),
		Wired:             os.Getenv("WMESH_UPLINK_WIRED_IF"),
		Mesh:              backhaul.cfg.IfName,
		WiredHealthTarget: os.Getenv("WMESH_UPLINK_HEALTH_TARGET"),
	}, uplink.LinuxOps{NativeStationPHY: &backhaul.cfg.Phy})
}
