//go:build linux

package main

import (
	"errors"
	"os"
	"strconv"

	"wantasticmesh/internal/routefailover"
)

// An L3 MLO deployment can explicitly nominate one address and gateway for
// handoff to the single-link station. Bridge deployments leave this disabled.
func newBackhaulRouteManagerFromEnv(backhaul *backhaulManager) (*routefailover.Manager, error) {
	addr := os.Getenv("WMESH_BACKHAUL_ROUTE_ADDR")
	gw := os.Getenv("WMESH_BACKHAUL_ROUTE_GW")
	if addr == "" && gw == "" {
		return nil, nil
	}
	if addr == "" || gw == "" || backhaul == nil || !backhaul.mlo.wanted() || !backhaul.wanted() {
		return nil, errors.New("backhaul route failover requires address, gateway, MLO, and single-link fallback")
	}
	metric := 100
	if value := os.Getenv("WMESH_BACKHAUL_ROUTE_METRIC"); value != "" {
		var err error
		metric, err = strconv.Atoi(value)
		if err != nil {
			return nil, errors.New("backhaul route metric must be an integer")
		}
	}
	return routefailover.New(routefailover.Config{
		MLO: backhaul.mlo.cfg.MLDIfName, Single: backhaul.cfg.IfName,
		Address: addr, Gateway: gw, Metric: metric,
	}, routefailover.LinuxOps{})
}
