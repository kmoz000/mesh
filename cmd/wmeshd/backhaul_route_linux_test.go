//go:build linux

package main

import (
	"testing"

	"wantasticmesh/internal/backhaul"
)

func TestBackhaulRouteRequiresExplicitRoutedMLOFallback(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{IfName: "wmbhsta0", SSID: "wmesh-bh"}}
	if route, err := newBackhaulRouteManagerFromEnv(m); err != nil || route != nil {
		t.Fatalf("default must be disabled: route=%v err=%v", route, err)
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_ADDR", "10.98.98.2/30")
	if _, err := newBackhaulRouteManagerFromEnv(m); err == nil {
		t.Fatal("accepted missing gateway")
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_GW", "10.98.98.1")
	if _, err := newBackhaulRouteManagerFromEnv(m); err == nil {
		t.Fatal("accepted route handoff without MLO")
	}
	m.mlo.cfg = backhaul.MLOConfig{MLDIfName: "wmbhmld0", SSID: "wmesh-mlo"}
	route, err := newBackhaulRouteManagerFromEnv(m)
	if err != nil || route == nil || route.Config().Metric != 100 {
		t.Fatalf("valid routed fallback: route=%v err=%v", route, err)
	}
	route.Close()
	t.Setenv("WMESH_BACKHAUL_ROUTE_METRIC", "bad")
	if _, err := newBackhaulRouteManagerFromEnv(m); err == nil {
		t.Fatal("accepted invalid metric")
	}
}
