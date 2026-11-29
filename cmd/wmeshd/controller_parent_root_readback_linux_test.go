//go:build linux

package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/wmproto"
)

func TestRootStationBindingRejectsStaleDuplicateAndInvalidIdentity(t *testing.T) {
	const boot = "96cb7daa-3775-449b-9306-f4c8df223067"
	const first = "a2000000000000000000000000000002"
	const second = "a2000000000000000000000000000003"
	valid := []byte(`{"boot_id":"` + boot + `","stations":[{"node_id":"` + first + `","station_mac":"02:00:00:00:00:02"},{"node_id":"` + second + `","station_mac":"02:00:00:00:00:03"}]}`)
	bindings, err := parseRootStationBindings(valid, boot)
	if err != nil || len(bindings) != 2 {
		t.Fatalf("valid binding rejected: count=%d err=%v", len(bindings), err)
	}
	for name, raw := range map[string][]byte{
		"wrong boot":        valid,
		"duplicate node":    []byte(`{"boot_id":"` + boot + `","stations":[{"node_id":"` + first + `","station_mac":"02:00:00:00:00:02"},{"node_id":"` + first + `","station_mac":"02:00:00:00:00:03"}]}`),
		"duplicate station": []byte(`{"boot_id":"` + boot + `","stations":[{"node_id":"` + first + `","station_mac":"02:00:00:00:00:02"},{"node_id":"` + second + `","station_mac":"02:00:00:00:00:02"}]}`),
		"multicast station": []byte(`{"boot_id":"` + boot + `","stations":[{"node_id":"` + first + `","station_mac":"03:00:00:00:00:02"}]}`),
		"malformed node":    []byte(`{"boot_id":"` + boot + `","stations":[{"node_id":"abc","station_mac":"02:00:00:00:00:02"}]}`),
	} {
		t.Run(name, func(t *testing.T) {
			wantBoot := boot
			if name == "wrong boot" {
				wantBoot = "another-boot"
			}
			if _, err := parseRootStationBindings(raw, wantBoot); err == nil {
				t.Fatal("unsafe binding accepted")
			}
		})
	}
}

func TestRootParentReadbackRejectsRemoteParentWithoutTouchingHostapd(t *testing.T) {
	root := pathTestID(1)
	node := pathTestID(3)
	r := &rootHostapdReadback{root: root, sta: map[wmproto.NodeID][6]byte{
		node: pathTestMAC(3),
	}}
	if r.CanObserve(node, pathTestID(2), pathTestMAC(1)) {
		t.Fatal("root readback claimed remote AP evidence")
	}
	if at, ok := r.Observe(node, pathTestID(2), pathTestMAC(1), time.Unix(1, 0)); ok || !at.IsZero() {
		t.Fatal("root readback verified remote AP")
	}
}

func TestRootParentReadbackRequiresAuthorizedAssociation(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        bool
	}{
		{"authorized", "00:03:7f:12:1b:1b\nflags=[AUTH][ASSOC][AUTHORIZED][MFP][HE][6GHZ]\n", true},
		{"associating", "flags=[AUTH][ASSOC]\n", false},
		{"not associated", "flags=[AUTH][AUTHORIZED]\n", false},
		{"failed query", "FAIL\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorizedStationFlags(tc.reply); got != tc.want {
				t.Fatalf("authorized=%v want %v", got, tc.want)
			}
		})
	}
}
