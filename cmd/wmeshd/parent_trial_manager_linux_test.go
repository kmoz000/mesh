//go:build linux

package main

import (
	"errors"
	"os"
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

func TestParentTrialConfiguredButInactiveMLO(t *testing.T) {
	link := &backhaul.Link{}
	m := &backhaulManager{cfg: backhaul.Config{SSID: "fallback"}, link: link,
		owned: false, profileOwned: true, mlo: mloManager{cfg: backhaul.MLOConfig{
			SSID: "mlo", MLDIfName: "parenttrial-absent-mld", Links: []backhaul.MLOLinkConfig{
				{IfName: "parenttrial-absent-member0"}, {IfName: "parenttrial-absent-member1"}}}}}
	if m.readyParentTrialLink() != link {
		t.Fatal("inactive MLO blocked a proven single-link profile")
	}
	got, err := m.beginParentTrial()
	if err != nil || got != link {
		t.Fatalf("inactive MLO begin: %p %v", got, err)
	}
	if m.readyParentTrialLink() != nil {
		t.Fatal("second worker entered active transaction")
	}
	m.reconcile(time.Now())
	if m.forming {
		t.Fatal("self-heal interleaved with parent trial")
	}
	m.mlo.state.Primary = "parenttrial-absent-member0"
	if err := m.promoteParentTrial(link, &backhaul.Link{}, "02:01:02:03:04:06", 5745); err == nil || m.link != link {
		t.Fatal("promotion crossed an MLO activation")
	}
	m.mlo.state = backhaul.MLOState{}
	m.endParentTrial()
	m.mlo.cfg.Links[0].IfName = "lo" // a real residual netdev, regardless of its owner
	if m.readyParentTrialLink() != nil {
		t.Fatal("residual MLO member netdev admitted")
	}
	m.mlo.cfg.Links[0].IfName = "parenttrial-absent-member0"
	m.mlo.state.Primary = "parenttrial-absent-member0"
	if m.readyParentTrialLink() != nil {
		t.Fatal("active MLO admitted")
	}
	m.mlo.state = backhaul.MLOState{}
	m.standbyRepairing = true
	if m.readyParentTrialLink() != nil {
		t.Fatal("standby repair interleaved")
	}
	m.standbyRepairing = false
	m.profileOwned = false // platform-created vdev remains observation-only
	if m.readyParentTrialLink() != nil || m.claimAdoptedParentProfile(nil) == nil || m.profileOwned || m.owned {
		t.Fatal("adopted vdev gained profile or teardown ownership without proof")
	}
}

func TestParentTrialRejectsResidualOrUncertainMLODevices(t *testing.T) {
	m := &backhaulManager{mlo: mloManager{cfg: backhaul.MLOConfig{
		SSID: "mlo", MLDIfName: "mld", Links: []backhaul.MLOLinkConfig{
			{IfName: "member0"}, {IfName: "member1"}}}}}
	for _, tc := range []struct {
		name, occupied string
		err            error
		want           bool
	}{
		{name: "absent", err: os.ErrNotExist, want: true},
		{name: "mld", occupied: "/sys/class/net/mld", err: os.ErrNotExist},
		{name: "member", occupied: "/sys/class/net/member1", err: os.ErrNotExist},
		{name: "unknown", err: errors.New("sysfs unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok := m.mloIdleForParentTrialLocked(func(name string) (os.FileInfo, error) {
				if name == tc.occupied {
					return nil, nil
				}
				return nil, tc.err
			})
			if ok != tc.want {
				t.Fatalf("idle=%t want=%t", ok, tc.want)
			}
		})
	}
	m.mlo.state.Active = []string{"member0"}
	if m.mloIdleForParentTrialLocked(func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }) {
		t.Fatal("active member admitted without live link handle")
	}
}
