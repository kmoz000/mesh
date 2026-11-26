//go:build linux

package main

import (
	"testing"

	"wantasticmesh/internal/backhaul"
)

func TestUplinkFailoverRequiresExplicitFourAddressBackhaul(t *testing.T) {
	t.Setenv("WMESH_UPLINK_FAILOVER", "1")
	t.Setenv("WMESH_UPLINK_BRIDGE", "br-lan")
	t.Setenv("WMESH_UPLINK_WIRED_IF", "eth1")
	m := &backhaulManager{cfg: backhaul.Config{IfName: "wmbhsta0", SSID: "mesh"}}
	if _, err := newUplinkManagerFromEnv(m); err == nil {
		t.Fatal("accepted a three-address backhaul")
	}
	m.cfg.FourAddr = true
	if up, err := newUplinkManagerFromEnv(m); err != nil || up == nil {
		t.Fatalf("valid single-link config: manager=%v error=%v", up, err)
	}
	m.mlo.cfg.SSID = "mlo"
	if _, err := newUplinkManagerFromEnv(m); err == nil {
		t.Fatal("accepted unverified MLO forwarding")
	}
}
