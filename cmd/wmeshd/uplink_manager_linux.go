//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"

	"wantasticmesh/internal/nl80211"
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
	}, nativeUplinkOps{phy: backhaul.cfg.Phy})
}

// Before detaching the wired port, verify the current station still has the
// requested four-address mode. A driver restart can recreate an interface.
type nativeUplinkOps struct {
	uplink.LinuxOps
	phy int
}

func (ops nativeUplinkOps) OwnAddressConflict(bridge, mesh string) (bool, error) {
	interfaces, err := nl80211.Interfaces()
	if err != nil {
		return false, fmt.Errorf("read native station mode: %w", err)
	}
	for _, iface := range interfaces {
		if iface.Name == mesh && iface.Wiphy == ops.phy && iface.Type == nl80211.InterfaceTypeStation && iface.FourAddr {
			return ops.LinuxOps.OwnAddressConflict(bridge, mesh)
		}
	}
	return false, fmt.Errorf("station %s on phy%d lacks live four-address confirmation", mesh, ops.phy)
}
