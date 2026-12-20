//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/controller"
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

func TestAdministrativeStationBindingKeepsAuthorizedSiblings(t *testing.T) {
	network := wmproto.NetworkID{1}
	root, active, revoked := wmproto.NodeID{1}, wmproto.NodeID{2}, wmproto.NodeID{3}
	authorized := map[wmproto.NodeID]bool{active: true}
	build := func(second wmproto.NodeID, mac string) []byte {
		return []byte(fmt.Sprintf(`{"schema":%q,"network_id":"%x","root_id":"%x","stations":[{"node_id":"%x","station_mac":"02:00:00:00:00:02"},{"node_id":"%x","station_mac":%q}]}`,
			adminRootStationSchema, network, root, active, second, mac))
	}
	got, err := parseAdminRootStationBindings(build(revoked, "02:00:00:00:00:03"), network, root, authorized)
	if err != nil || len(got) != 1 || got[active] != [6]byte{2, 0, 0, 0, 0, 2} {
		t.Fatalf("active sibling lost: bindings=%v err=%v", got, err)
	}
	for _, invalid := range [][]byte{build(root, "02:00:00:00:00:03"), build(revoked, "02:00:00:00:00:02")} {
		if _, err := parseAdminRootStationBindings(invalid, network, root, authorized); err == nil {
			t.Fatal("malformed mapping survived partial revocation")
		}
	}
}

func TestAdministrativeStationBindingSurvivesControllerBootsButRequiresCurrentKeystore(t *testing.T) {
	network := wmproto.NetworkID{1, 2, 3, 4, 5, 6, 7, 8}
	root, node := wmproto.NodeID{0xc0, 1}, wmproto.NodeID{0xa0, 2}
	data := []byte(fmt.Sprintf(`{"schema":%q,"network_id":"%x","root_id":"%x","stations":[{"node_id":"%x","station_mac":"02:00:00:00:00:02"}]}`,
		adminRootStationSchema, network, root, node))
	allowed := map[wmproto.NodeID]bool{node: true}
	if got, err := parseAdminRootStationBindings(data, network, root, allowed); err != nil || len(got) != 1 {
		t.Fatalf("valid durable mapping: count=%d err=%v", len(got), err)
	}
	if _, err := parseAdminRootStationBindings(data, network, root, nil); err == nil {
		t.Fatal("revoked node retained an administrative binding")
	}
	for name, raw := range map[string][]byte{
		"wrong network":      []byte(strings.Replace(string(data), fmt.Sprintf(`"network_id":"%x"`, network), `"network_id":"0000000000000000"`, 1)),
		"wrong root":         []byte(strings.Replace(string(data), fmt.Sprintf(`"root_id":"%x"`, root), `"root_id":"00000000000000000000000000000000"`, 1)),
		"boot receipt":       []byte(`{"boot_id":"old-boot","stations":[{"node_id":"a0020000000000000000000000000000","station_mac":"02:00:00:00:00:02"}]}`),
		"unknown boot field": []byte(strings.Replace(string(data), `"stations":`, `"boot_id":"old-boot","stations":`, 1)),
		"duplicate node":     []byte(strings.Replace(string(data), `}]}`, `},{"node_id":"a0020000000000000000000000000000","station_mac":"02:00:00:00:00:03"}]}`, 1)),
		"duplicate MAC":      []byte(strings.Replace(string(data), `}]}`, `},{"node_id":"a0030000000000000000000000000000","station_mac":"02:00:00:00:00:02"}]}`, 1)),
		"multicast MAC":      []byte(strings.Replace(string(data), `02:00:00:00:00:02`, `03:00:00:00:00:02`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseAdminRootStationBindings(raw, network, root, allowed); err == nil {
				t.Fatal("unsafe administrative binding accepted")
			}
		})
	}
	if os.Geteuid() != 0 {
		t.Skip("private root-owned file validation requires root")
	}
	privateDir := t.TempDir()
	if err := os.Chmod(privateDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(privateDir, "admin-stations.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, seed := range []byte{1, 2} { // two different controller process boots
		ctrl, err := controller.New(network, root, bytes.NewReader(bytes.Repeat([]byte{seed}, 128)))
		if err != nil {
			t.Fatal(err)
		}
		if err := ctrl.AddAgent(node, 1, bytes.Repeat([]byte{0x6b}, wmproto.KeySize)); err != nil {
			t.Fatal(err)
		}
		if got, err := loadAdminRootStationBindings(path, network, root, ctrl); err != nil || len(got) != 1 {
			t.Fatalf("boot seed=%d: count=%d err=%v", seed, len(got), err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadAdminRootStationBindings(path, network, root, ctrl); err == nil {
			t.Fatal("world-readable administrative mapping accepted")
		}
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(privateDir, "alias.json")
		if err := os.Symlink(path, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := loadAdminRootStationBindings(alias, network, root, ctrl); err == nil {
			t.Fatal("symlink administrative mapping accepted")
		}
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(privateDir, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := loadAdminRootStationBindings(path, network, root, ctrl); err == nil {
			t.Fatal("public administrative mapping directory accepted")
		}
		if err := os.Chmod(privateDir, 0700); err != nil {
			t.Fatal(err)
		}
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

// Called by tools/vlab/shared-phy-ownership.sh in a private hwsim mount namespace.
func TestGuestSharedPHYAPOwner(t *testing.T) {
	own, other := os.Getenv("CAMESH_GUEST_OWN_AP"), os.Getenv("CAMESH_GUEST_OTHER_AP")
	if own == "" {
		t.Skip("requires a provisioned OpenWrt hwsim fixture")
	}
	if (own != "wmbh0" && own != "wmbh1") || own == other {
		t.Fatal("invalid fixture scope")
	}
	ap := func(name string) [6]byte {
		b, err := os.ReadFile("/sys/class/net/" + name + "/address")
		if err != nil {
			t.Fatal(err)
		}
		return parseMAC(strings.TrimSpace(string(b)))
	}
	socket, err := rootOwnedAPSocket(ap(own))
	if err != nil || filepath.Base(socket) != own {
		t.Fatalf("own AP lookup: %s %v", socket, err)
	}
	if socket, err = rootOwnedAPSocket(ap(other)); err == nil {
		t.Fatalf("unexpected sibling AP authority: %s", socket)
	}
	parent := wmproto.NodeID{1}
	child := wmproto.NodeID{2}
	reader := rootHostapdReadback{root: parent, sta: map[wmproto.NodeID][6]byte{child: ap("capgtsta")}}
	_, associated := reader.Observe(child, parent, ap(own), time.Time{})
	expected := os.Getenv("CAMESH_GUEST_ASSOCIATED_AP")
	if expected != own && expected != other {
		t.Fatal("missing associated AP expectation")
	}
	if associated != (expected == own) {
		t.Fatalf("incorrect local station proof from %s while associated to %s", own, expected)
	}
	t.Logf("owner=%s sibling=%s own_ap_authorized_station=%t selected_ap=%s", own, other, associated, expected)
}
