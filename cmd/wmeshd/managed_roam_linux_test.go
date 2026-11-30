//go:build linux

package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestManagedSelectionRequiresFreshLocalAgreement(t *testing.T) {
	const a = "06:03:7f:12:15:15"
	const b = "0a:03:7f:12:15:15"
	selectB := "WNM: Transition to BSS " + b + " based on BSS Transition Management Request (old BSSID " + a + " after_new_scan=0)"
	accepted := "WNM: Send BSS Transition Management Response to " + a + " dialog_token=12 status=0 reason=0 delay=0"
	now := time.Now()
	for _, tc := range []struct {
		name   string
		events []string
		gap    time.Duration
		want   bool
	}{
		{"matched", []string{selectB, accepted}, time.Millisecond, true},
		{"unselected", []string{accepted}, 0, false},
		{"out of order", []string{accepted, selectB}, 0, false},
		{"expired", []string{selectB, accepted}, 2 * time.Second, false},
		{"foreign target", []string{strings.Replace(selectB, b, a, 1), accepted}, 0, false},
		{"foreign source", []string{selectB, strings.Replace(accepted, a, b, 1)}, 0, false},
		{"rejected", []string{selectB, strings.Replace(accepted, "status=0", "status=7", 1)}, 0, false},
		{"interleaved", []string{selectB, "WNM: Transition to BSS invalid", accepted}, 0, false},
		{"replay", []string{selectB, accepted, accepted}, 0, false},
		{"invalid token", []string{selectB, strings.Replace(accepted, "token=12", "token=256", 1)}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := managedSelection{source: a, target: b}
			got := false
			for i, event := range tc.events {
				got = w.observe(event, now.Add(time.Duration(i)*tc.gap))
			}
			if got != tc.want {
				t.Fatalf("accepted %v", got)
			}
		})
	}
	if managedDebugPrefix.MatchString("1795997022.355: EAP log ssid=WNM: Transition to BSS " + b) {
		t.Fatal("treated payload as trusted event")
	}
}

type managedTestCtrl struct {
	pin          string
	foreign      bool
	disconnected bool
	writes       []string
}

func (c *managedTestCtrl) Request(cmd string, _ time.Duration) (string, error) {
	switch cmd {
	case "GET_NETWORK 0 ssid":
		if c.foreign {
			return "other", nil
		}
		return "test", nil
	case "GET_NETWORK 0 key_mgmt":
		return "SAE", nil
	case "GET_NETWORK 0 ieee80211w":
		return "2", nil
	case "GET_NETWORK 0 bssid":
		return c.pin, nil
	case "STATUS":
		s := "COMPLETED"
		if c.disconnected {
			s = "DISCONNECTED"
		}
		return "address=02:00:00:00:00:01\nwpa_state=" + s, nil
	case "SET_NETWORK 0 bssid any":
		c.pin = "FAIL"
	case "RECONNECT":
		c.disconnected = false
	default:
		return "", errors.New("unknown")
	}
	c.writes = append(c.writes, cmd)
	return "OK", nil
}
func TestManagedRollbackRestoresOnlyOwnedPin(t *testing.T) {
	const target = "02:00:00:00:00:02"
	for _, tc := range []struct {
		name, pin             string
		foreign, disconnected bool
		writes                int
		success               bool
	}{
		{"owned disconnected", target, false, true, 2, true},
		{"owned connected", target, false, false, 1, true},
		{"interrupted before pin", "FAIL", false, true, 1, true},
		{"unpinned connected", "FAIL", false, false, 0, true},
		{"foreign pin", "02:00:00:00:00:03", false, true, 0, false},
		{"replaced profile", target, true, true, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := managedTestCtrl{pin: tc.pin, foreign: tc.foreign, disconnected: tc.disconnected}
			m := managedStation{ctrl: &c, id: "0", networkName: "test", stationMAC: "02:00:00:00:00:01"}
			err := m.restore(target)
			if (err == nil) != tc.success || len(c.writes) != tc.writes {
				t.Fatalf("err=%v writes=%v", err, c.writes)
			}
		})
	}
}
