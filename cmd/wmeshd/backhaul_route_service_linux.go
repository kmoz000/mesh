//go:build linux

package main

import (
	"errors"
	"fmt"
	"net/netip"
	"os"

	"wantasticmesh/internal/routefailover"
)

// Only an explicit opt-in starts the service worker. Externally provisioned
// stations require their exact interface names and pre-existing route; the
// agent does not form or modify their radio profiles.
func backhaulRouteServiceFromEnv(m *routefailover.Manager) (*routefailover.ServicePolicy, error) {
	mode := os.Getenv("WMESH_BACKHAUL_ROUTE_SERVICE")
	if mode == "" || mode == "0" {
		if marked := os.Getenv("WMESH_BACKHAUL_ROUTE_MARKED_RETURN"); marked != "" && marked != "0" {
			return nil, errors.New("marked return requires service route opt-in")
		}
		for _, key := range []string{"WMESH_BACKHAUL_ROUTE_SERVICE_TARGET", "WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE",
			"WMESH_BACKHAUL_ROUTE_WIRED_IF", "WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE", "WMESH_BACKHAUL_ROUTE_MLO_IF", "WMESH_BACKHAUL_ROUTE_SINGLE_IF",
			"WMESH_BACKHAUL_ROUTE_SAME_PHY", "WMESH_BACKHAUL_ROUTE_STANDBY_CONTROL", "WMESH_BACKHAUL_ROUTE_STANDBY_SSID",
			"WMESH_BACKHAUL_ROUTE_STANDBY_BSSID", "WMESH_BACKHAUL_ROUTE_MLD_ADDRESS",
			"WMESH_BACKHAUL_ROUTE_PRIMARY_CONTROL", "WMESH_BACKHAUL_ROUTE_PRIMARY_SSID", "WMESH_BACKHAUL_ROUTE_PRIMARY_MLD_ADDRESS"} {
			if os.Getenv(key) != "" {
				return nil, fmt.Errorf("%s requires service route opt-in", key)
			}
		}
		return nil, nil
	}
	if mode != "1" || m == nil {
		return nil, errors.New("service route requires opt-in and a dedicated address/route configuration")
	}
	standby, err := netip.ParseAddr(os.Getenv("WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE"))
	if err != nil {
		return nil, fmt.Errorf("service route standby source: %w", err)
	}
	endpoint, err := netip.ParseAddrPort(os.Getenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET"))
	if err != nil {
		return nil, fmt.Errorf("service route endpoint: %w", err)
	}
	p := &routefailover.ServicePolicy{StandbySource: standby, Endpoint: endpoint, WiredPrimary: os.Getenv("WMESH_BACKHAUL_ROUTE_WIRED_IF") != ""}
	switch os.Getenv("WMESH_BACKHAUL_ROUTE_MARKED_RETURN") {
	case "", "0":
	case "1":
		p.MarkedWiredReturn = true
	default:
		return nil, errors.New("marked return opt-in must be 0 or 1")
	}
	if value := os.Getenv("WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE"); value != "" {
		p.PrimarySource, err = netip.ParseAddr(value)
		if err != nil {
			return nil, fmt.Errorf("service route primary return source: %w", err)
		}
	}
	repair := routefailover.PrimaryRepairProof{
		ControlSocket: os.Getenv("WMESH_BACKHAUL_ROUTE_PRIMARY_CONTROL"),
		SSID:          os.Getenv("WMESH_BACKHAUL_ROUTE_PRIMARY_SSID"),
		MLDAddress:    os.Getenv("WMESH_BACKHAUL_ROUTE_PRIMARY_MLD_ADDRESS"),
	}
	if repair != (routefailover.PrimaryRepairProof{}) {
		p.PrimaryRepair = &repair
	}
	samePHY := os.Getenv("WMESH_BACKHAUL_ROUTE_SAME_PHY")
	if samePHY != "" && samePHY != "0" && samePHY != "1" {
		return nil, errors.New("same-PHY service route option must be 0 or 1")
	}
	if samePHY == "1" {
		p.SamePHY = &routefailover.SamePHYProof{
			ControlSocket: os.Getenv("WMESH_BACKHAUL_ROUTE_STANDBY_CONTROL"),
			SSID:          os.Getenv("WMESH_BACKHAUL_ROUTE_STANDBY_SSID"),
			BSSID:         os.Getenv("WMESH_BACKHAUL_ROUTE_STANDBY_BSSID"),
			MLDAddress:    os.Getenv("WMESH_BACKHAUL_ROUTE_MLD_ADDRESS"),
		}
	} else {
		for _, key := range []string{"WMESH_BACKHAUL_ROUTE_STANDBY_CONTROL", "WMESH_BACKHAUL_ROUTE_STANDBY_SSID",
			"WMESH_BACKHAUL_ROUTE_STANDBY_BSSID", "WMESH_BACKHAUL_ROUTE_MLD_ADDRESS"} {
			if os.Getenv(key) != "" {
				return nil, fmt.Errorf("%s requires same-PHY service mode", key)
			}
		}
	}
	if err := p.Validate(m.Config()); err != nil {
		return nil, err
	}
	return p, nil
}

func wiredProbeGuard(spec string, watch bool) error {
	return routefailover.RunMarkedProbeGuard(spec, watch)
}
