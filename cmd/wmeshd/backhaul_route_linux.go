//go:build linux

package main

import (
	"errors"
	"net/netip"
	"os"
	"strconv"

	"wantasticmesh/internal/routefailover"
)

// An L3 MLO deployment can explicitly nominate one address and gateway for
// handoff to the single-link station. Bridge deployments leave this disabled.
func newBackhaulRouteManagerFromEnv(backhaul *backhaulManager) (*routefailover.Manager, error) {
	addr := os.Getenv("WMESH_BACKHAUL_ROUTE_ADDR")
	gw := os.Getenv("WMESH_BACKHAUL_ROUTE_GW")
	var serviceHost string
	switch scope := os.Getenv("WMESH_BACKHAUL_ROUTE_SCOPE"); scope {
	case "", "default":
	case "service":
		if os.Getenv("WMESH_BACKHAUL_ROUTE_SERVICE") != "1" || addr == "" || gw == "" {
			return nil, errors.New("service host route requires service mode and a dedicated address and gateway")
		}
		endpoint, err := netip.ParseAddrPort(os.Getenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET"))
		if err != nil || !endpoint.Addr().Is4() || endpoint.Port() == 0 {
			return nil, errors.New("service host route requires an IPv4 TCP endpoint")
		}
		serviceHost = endpoint.Addr().String()
	default:
		return nil, errors.New("backhaul route scope must be default or service")
	}
	wired := os.Getenv("WMESH_BACKHAUL_ROUTE_WIRED_IF")
	if wired != "" && (serviceHost == "" || os.Getenv("WMESH_BACKHAUL_ROUTE_MLO_IF") != "") {
		return nil, errors.New("wired primary requires service host scope and no MLO interface")
	}
	if addr == "" && gw == "" {
		return nil, nil
	}
	if addr == "" || gw == "" {
		return nil, errors.New("backhaul route failover requires address and gateway")
	}
	mloIf, singleIf := os.Getenv("WMESH_BACKHAUL_ROUTE_MLO_IF"), os.Getenv("WMESH_BACKHAUL_ROUTE_SINGLE_IF")
	if os.Getenv("WMESH_BACKHAUL_ROUTE_SERVICE") == "1" {
		if wired != "" {
			mloIf = wired
		}
		if mloIf == "" || singleIf == "" ||
			(backhaul != nil && (backhaul.wanted() || backhaul.mlo.wanted())) {
			return nil, errors.New("service route requires an externally provisioned primary and standby and exclusive control of their route")
		}
	} else {
		if mloIf != "" || singleIf != "" {
			return nil, errors.New("external route interfaces require service mode")
		}
		if backhaul == nil || !backhaul.mlo.wanted() || !backhaul.wanted() {
			return nil, errors.New("backhaul route failover requires MLO and single-link fallback, or explicit external service interfaces")
		}
		mloIf, singleIf = backhaul.mlo.cfg.MLDIfName, backhaul.cfg.IfName
	}
	metric := 100
	if value := os.Getenv("WMESH_BACKHAUL_ROUTE_METRIC"); value != "" {
		var err error
		metric, err = strconv.Atoi(value)
		if err != nil {
			return nil, errors.New("backhaul route metric must be an integer")
		}
	}
	return routefailover.NewLinuxOwner(routefailover.Config{
		MLO: mloIf, Single: singleIf, WiredPrimary: wired != "",
		Address: addr, Gateway: gw, Metric: metric, ServiceHost: serviceHost,
	})
}
