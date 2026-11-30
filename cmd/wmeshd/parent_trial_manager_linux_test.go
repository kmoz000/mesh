//go:build linux

package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
)

func TestParentTrialManagerExcludesSelfHealAndPromotesAtomically(t *testing.T) {
	oldLink, newLink := &backhaul.Link{}, &backhaul.Link{}
	m := &backhaulManager{cfg: backhaul.Config{SSID: "mesh", BSSID: "02:01:02:03:04:05"},
		link: oldLink, owned: true, profileOwned: true, wait: 0}
	selected, err := m.beginParentTrial()
	if err != nil || selected != oldLink {
		t.Fatalf("begin: %p %v", selected, err)
	}
	if peers := m.MeasuredPeers(); len(peers) != 0 {
		t.Fatalf("reported a parent while the station could be switching: %v", peers)
	}
	m.reconcile(time.Now())
	if m.forming || m.link != oldLink {
		t.Fatal("self-heal started during trial")
	}
	if _, err := m.beginParentTrial(); err == nil {
		t.Fatal("concurrent trial accepted")
	}
	if err := m.promoteParentTrial(oldLink, newLink, "02:01:02:03:04:06", 6595); err != nil {
		t.Fatal(err)
	}
	if m.link != newLink || m.cfg.BSSID != "02:01:02:03:04:06" || m.cfg.ScanFreqMHz != 6595 {
		t.Fatal("manager did not record target")
	}
	if err := m.promoteParentTrial(oldLink, newLink, "", 0); err == nil {
		t.Fatal("stale promotion accepted")
	}
	if err := m.promoteParentTrial(newLink, oldLink, "02:01:02:03:04:05", 5180); err != nil {
		t.Fatal(err)
	}
	m.endParentTrial()
	if m.parentTrialActive || m.link != oldLink || m.cfg.BSSID != "02:01:02:03:04:05" {
		t.Fatal("rollback did not release manager")
	}
}
