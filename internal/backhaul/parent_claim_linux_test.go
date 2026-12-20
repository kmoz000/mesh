//go:build linux

package backhaul

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

type fakeOwnerProof struct{ valid bool }

func (f fakeOwnerProof) Verify(ifname string, ifindex int, id string, a ParentAssociation) error {
	if f.valid && ifname == "mesh0" && ifindex == 44 && id == "0" && sameTrialAssociation(a, oldParent) {
		return nil
	}
	return ErrParentTrialInvalid
}

func TestOwnerMarkerVerifiesOpenedFile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("owner proofs must belong to root")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "owner")
	if err := os.WriteFile(path, []byte("ifname=mesh0\nifindex=44\nnetwork_id=0\nbssid=02:01:02:03:04:05\n"), 0600); err != nil {
		t.Fatal(err)
	}
	verify := func(name string) error {
		return (BackhaulOwnerMarkerProof{Path: name}).Verify("mesh0", 44, "0", oldParent)
	}
	if err := verify(path); err != nil {
		t.Fatalf("fresh operator proof: %v", err)
	}
	link := filepath.Join(dir, "indirect")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{link, fifo} {
		if verify(invalid) == nil {
			t.Fatalf("accepted indirect or nonregular marker %s", invalid)
		}
	}
	stale := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, stale, stale); err != nil {
		t.Fatal(err)
	}
	if verify(path) == nil {
		t.Fatal("accepted an expired proof")
	}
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

func TestListedUnpinnedProfileRequiresMatchingIdentity(t *testing.T) {
	const header = "network id / ssid / bssid / flags\n"
	const row = "0\tmesh\tany\t[DISABLED]\n"
	if !listedUnpinnedProfile(header+row+"1\tmesh\t02:01:02:03:04:07\t[CURRENT]\n", "0", qc("mesh")) {
		t.Fatal("could not verify disabled source profile during rollback")
	}
	for _, list := range []string{
		"FAIL", row, header, header + row + row,
		header + "1\tmesh\tany\t[CURRENT]\n",
		header + "0\tother\tany\t[CURRENT]\n",
		header + "0\tmesh\t02:01:02:03:04:05\t[CURRENT]\n",
		header + "0\tmesh\tany",
	} {
		if listedUnpinnedProfile(list, "0", qc("mesh")) {
			t.Fatalf("accepted ambiguous or foreign profile: %q", list)
		}
	}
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
