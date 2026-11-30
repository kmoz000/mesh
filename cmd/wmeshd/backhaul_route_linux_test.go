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

func TestServiceRouteAcceptsOnlyExternalPreexistingStationNames(t *testing.T) {
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE", "1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_ADDR", "198.18.80.2/30")
	t.Setenv("WMESH_BACKHAUL_ROUTE_GW", "198.18.80.1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_MLO_IF", "mldtrial0")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SINGLE_IF", "statrial0")
	t.Setenv("WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE", "198.18.81.2")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET", "198.18.80.1:5202")
	m, err := newBackhaulRouteManagerFromEnv(&backhaulManager{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.Config().MLO != "mldtrial0" || m.Config().Single != "statrial0" {
		t.Fatalf("wrong externally owned stations: %+v", m.Config())
	}
	if p, err := backhaulRouteServiceFromEnv(m); err != nil || p == nil || p.PrimarySource.IsValid() {
		t.Fatalf("external service policy not accepted: p=%+v err=%v", p, err)
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE", "198.18.82.2")
	if p, err := backhaulRouteServiceFromEnv(m); err != nil || p == nil || !p.PrimarySource.IsValid() {
		t.Fatalf("explicit verified return source not accepted: p=%+v err=%v", p, err)
	}
	managed := &backhaulManager{cfg: backhaul.Config{IfName: "wmbhsta0", SSID: "wmesh-bh"}}
	if _, err := newBackhaulRouteManagerFromEnv(managed); err == nil {
		t.Fatal("service route accepted a concurrent daemon-owned radio profile")
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE", "0")
	if _, err := backhaulRouteServiceFromEnv(m); err == nil {
		t.Fatal("service policy accepted feature fields without opt-in")
	}
}

func TestServiceHostRouteUsesConfiguredProbeEndpoint(t *testing.T) {
	t.Setenv("WMESH_BACKHAUL_ROUTE_SCOPE", "service")
	t.Setenv("WMESH_BACKHAUL_ROUTE_ADDR", "198.18.80.2/30")
	t.Setenv("WMESH_BACKHAUL_ROUTE_GW", "198.18.80.1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_MLO_IF", "mldtrial0")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SINGLE_IF", "statrial0")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET", "198.18.84.1:5202")
	if _, err := newBackhaulRouteManagerFromEnv(nil); err == nil {
		t.Fatal("host scope accepted without service mode")
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE", "1")
	m, err := newBackhaulRouteManagerFromEnv(nil)
	if err != nil {
		t.Fatal(err)
	}
	host := m.Config().ServiceHost
	m.Close()
	if host != "198.18.84.1" {
		t.Fatalf("managed host = %q", host)
	}
	for _, target := range []string{"", "[::1]:5202", "198.18.84.1:0"} {
		t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET", target)
		if _, err := newBackhaulRouteManagerFromEnv(nil); err == nil {
			t.Fatalf("invalid target accepted: %q", target)
		}
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_SCOPE", "other")
	if _, err := newBackhaulRouteManagerFromEnv(nil); err == nil {
		t.Fatal("invalid scope selected a route")
	}
}

func TestDedicatedServicePrimaryRepairFromEnv(t *testing.T) {
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE", "1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SCOPE", "service")
	t.Setenv("WMESH_BACKHAUL_ROUTE_ADDR", "198.18.78.2/30")
	t.Setenv("WMESH_BACKHAUL_ROUTE_GW", "198.18.78.1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_MLO_IF", "mld0")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SINGLE_IF", "single0")
	t.Setenv("WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE", "198.18.79.2")
	t.Setenv("WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE", "198.18.80.2")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET", "198.18.87.1:8080")
	m, err := newBackhaulRouteManagerFromEnv(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	p, err := backhaulRouteServiceFromEnv(m)
	if err != nil || p.PrimaryRepair != nil {
		t.Fatalf("unexpected default repair policy: %+v, %v", p, err)
	}
	const socket = "/run/wpa_supplicant/mld0"
	t.Setenv("WMESH_BACKHAUL_ROUTE_PRIMARY_CONTROL", socket)
	if _, err := backhaulRouteServiceFromEnv(m); err == nil {
		t.Fatal("accepted partial primary repair identity")
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_PRIMARY_SSID", "sim-mlo")
	t.Setenv("WMESH_BACKHAUL_ROUTE_PRIMARY_MLD_ADDRESS", "02:00:00:00:00:00")
	p, err = backhaulRouteServiceFromEnv(m)
	if err != nil || p.PrimaryRepair == nil || p.PrimaryRepair.ControlSocket != socket ||
		p.PrimaryRepair.SSID != "sim-mlo" || p.PrimaryRepair.MLDAddress != "02:00:00:00:00:00" {
		t.Fatalf("primary repair policy: %+v, %v", p, err)
	}
}

func TestWiredServicePrimaryNeedsDedicatedHostAndNoMLD(t *testing.T) {
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE", "1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_WIRED_IF", "eth-private")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SINGLE_IF", "station")
	t.Setenv("WMESH_BACKHAUL_ROUTE_ADDR", "198.18.70.2/30")
	t.Setenv("WMESH_BACKHAUL_ROUTE_GW", "198.18.70.1")
	t.Setenv("WMESH_BACKHAUL_ROUTE_SERVICE_TARGET", "198.18.74.1:5202")
	t.Setenv("WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE", "198.18.72.2")
	if _, err := newBackhaulRouteManagerFromEnv(nil); err == nil {
		t.Fatal("accepted default route")
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_SCOPE", "service")
	m, err := newBackhaulRouteManagerFromEnv(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	p, err := backhaulRouteServiceFromEnv(m)
	if err != nil || !p.WiredPrimary || m.Config().MLO != "eth-private" {
		t.Fatalf("wired mode: policy=%+v error=%v", p, err)
	}
	t.Setenv("WMESH_BACKHAUL_ROUTE_MLO_IF", "other")
	if _, err := newBackhaulRouteManagerFromEnv(nil); err == nil {
		t.Fatal("accepted conflicting primary")
	}
}
