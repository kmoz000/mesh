//go:build linux

package backhaul

import (
	"net"
	"path/filepath"
	"strings"
	"testing"

	"wantasticmesh/internal/hostapd"
)

type fakeOwnerProof struct{ valid bool }

func (f fakeOwnerProof) Verify(ifname string, ifindex int, id string, a ParentAssociation) error {
	if f.valid && ifname == "mesh0" && ifindex == 44 && id == "0" && sameTrialAssociation(a, oldParent) {
		return nil
	}
	return ErrParentTrialInvalid
}

func TestClaimAdoptedParentLinkRequiresExactRuntimeAndIndependentProof(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		var buf [512]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := strings.TrimPrefix(string(buf[:n]), "IFNAME=mesh0 ")
			reply := "FAIL\n"
			switch cmd {
			case "STATUS":
				reply = "bssid=02:01:02:03:04:05\nssid=mesh\nfreq=5180\nid=0\nwpa_state=COMPLETED\n"
			case "LIST_NETWORKS":
				reply = "network id / ssid / bssid / flags\n0\tmesh\t02:01:02:03:04:05\t[CURRENT]\n"
			case "GET_NETWORK 0 ssid":
				reply = "\"mesh\"\n"
			case "GET_NETWORK 0 key_mgmt":
				reply = "SAE\n"
			case "GET_NETWORK 0 ieee80211w":
				reply = "2\n"
			case "GET_NETWORK 0 bssid":
				reply = "02:01:02:03:04:05\n"
			}
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	conn, err := hostapd.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	l := &Link{cfg: Config{IfName: "mesh0", SSID: "mesh", SAEPassword: "dummy", GlobalCtrl: path,
		BSSID: formatCandidateMAC(oldParent.BSSID), ScanFreqMHz: 5180},
		ifindex: 44, ifpfx: "IFNAME=mesh0 ", g: conn}
	if claimed, err := ClaimAdoptedParentLink(l, fakeOwnerProof{valid: false}); err == nil || claimed != nil {
		t.Fatal("accepted adopted station without owner proof")
	}
	claimed, err := ClaimAdoptedParentLink(l, fakeOwnerProof{valid: true})
	if err != nil || claimed == nil || claimed.netID != "0" || l.netID != "" {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	claimed.Detach()
}

func TestOneCurrentNetworkRejectsAmbiguousOrMismatchedProfiles(t *testing.T) {
	base := "network id / ssid / bssid / flags\n0\tmesh\tany\t[CURRENT]\n"
	if !oneCurrentNetwork(base, "0", "mesh", oldParent.BSSID) {
		t.Fatal("single current network rejected")
	}
	for _, bad := range []string{
		base + "1\tmesh\tany\t[CURRENT]\n",
		"0\tother\tany\t[CURRENT]\n",
		"0\tmesh\t02:01:02:03:04:06\t[CURRENT]\n",
	} {
		if oneCurrentNetwork(bad, "0", "mesh", oldParent.BSSID) {
			t.Fatalf("ambiguous profile accepted: %q", bad)
		}
	}
}
