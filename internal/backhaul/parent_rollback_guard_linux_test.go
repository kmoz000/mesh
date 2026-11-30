//go:build linux

package backhaul

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary stands in for wmeshd's private helper command. It runs in
// a separate session and process, so expiry proceeds without the caller's
// goroutine or a retained manager object.
func TestDetachedGuardHelperProcess(t *testing.T) {
	if len(os.Args) < 2 || !strings.HasPrefix(os.Args[1], "-test.run=^TestDetachedGuardHelperProcess$") {
		return
	}
	if err := RunParentRollbackGuard(os.Args[len(os.Args)-1], os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestDetachedGuardRestoresOnExpiryWithoutDaemon(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	var mu sync.Mutex
	current := "0"
	selectOld := 0
	removeCalls := 0
	oldProfileBSSID := formatCandidateMAC(oldParent.BSSID)
	rejoinedCandidate := false
	roams := 0
	targetProfileBSSID := formatCandidateMAC(newParent.BSSID)
	go func() {
		var buf [512]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := strings.TrimPrefix(string(buf[:n]), "IFNAME=lo ")
			mu.Lock()
			reply := "FAIL\n"
			if strings.HasPrefix(cmd, "REMOVE_NETWORK ") {
				removeCalls++
			}
			switch cmd {
			case "STATUS":
				if current == "0" && rejoinedCandidate {
					reply = "id=0\nssid=mesh\nbssid=" + formatCandidateMAC(newParent.BSSID) + "\nfreq=5955\nwpa_state=COMPLETED\n"
				} else if current == "0" {
					reply = "id=0\nssid=mesh\nbssid=" + formatCandidateMAC(oldParent.BSSID) + "\nfreq=5180\nwpa_state=COMPLETED\n"
				} else if current == "" {
					reply = "wpa_state=SCANNING\n"
				} else {
					reply = "id=1\nssid=mesh\nbssid=" + formatCandidateMAC(newParent.BSSID) + "\nfreq=5955\nwpa_state=COMPLETED\n"
				}
			case "LIST_NETWORKS":
				reply = "network id / ssid / bssid / flags\n0\tmesh\t" + formatCandidateMAC(oldParent.BSSID) + "\t[DISABLED]\n1\tmesh\t" + targetProfileBSSID + "\t\n"
			case "GET_NETWORK 0 ssid", "GET_NETWORK 1 ssid":
				reply = "\"mesh\"\n"
			case "GET_NETWORK 0 key_mgmt", "GET_NETWORK 1 key_mgmt":
				reply = "SAE\n"
			case "GET_NETWORK 0 ieee80211w", "GET_NETWORK 1 ieee80211w":
				reply = "2\n"
			case "GET_NETWORK 0 bssid":
				reply = oldProfileBSSID + "\n"
			case "GET_NETWORK 1 bssid":
				reply = targetProfileBSSID + "\n"
			case "ROAM " + formatCandidateMAC(oldParent.BSSID):
				rejoinedCandidate = false
				roams++
				reply = "OK\n"
			case "SELECT_NETWORK 0":
				current, selectOld, reply = "0", selectOld+1, "OK\n"
			}
			mu.Unlock()
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	boot, err := routerBootID()
	if err != nil {
		t.Fatal(err)
	}
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	deadline := func() time.Duration {
		now, err := parentGuardUptime()
		if err != nil {
			t.Fatal(err)
		}
		return now + 500*time.Millisecond
	}
	spec := ParentRollbackSpec{BootID: boot, IfName: "lo", IfIndex: lo.Index,
		GlobalCtrl: path, OldID: "0", TargetID: "1", Old: oldParent, Target: newParent,
		OldProfile:     parentProfileFingerprint{SSID: "\"mesh\"", KeyMgmt: "SAE", PMF: "2", BSSID: formatCandidateMAC(oldParent.BSSID)},
		NewProfile:     parentProfileFingerprint{SSID: "\"mesh\"", KeyMgmt: "SAE", PMF: "2", BSSID: formatCandidateMAC(newParent.BSSID)},
		DeadlineUptime: deadline()}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	guard, err := startDetachedParentGuardWith(exe, []string{"-test.run=^TestDetachedGuardHelperProcess$"}, spec)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Disarm()
	mu.Lock()
	current = "1" // daemon's SELECT_NETWORK, then simulated daemon crash
	mu.Unlock()
	testTimeout := time.After(4 * time.Second)
	for {
		mu.Lock()
		gotID, calls, removes := current, selectOld, removeCalls
		mu.Unlock()
		if gotID == "0" && calls == 1 {
			if removes != 0 {
				t.Fatal("guard deleted a network profile")
			}
			break
		}
		select {
		case <-testTimeout:
			t.Fatalf("detached guard did not restore old network: id=%s calls=%d", gotID, calls)
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}
	// Exercise loss during the new association, when STATUS has no network ID.
	spec.DeadlineUptime = deadline()
	lost, err := startDetachedParentGuardWith(exe, []string{"-test.run=^TestDetachedGuardHelperProcess$"}, spec)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	current = ""
	mu.Unlock()
	if err := lost.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	recovered := current == "0" && selectOld == 2
	mu.Unlock()
	if !recovered {
		t.Fatal("unassociated target did not restore original profile")
	}

	// The daemon re-selected the old wildcard profile before dying. The
	// supplicant picked the failed candidate while keeping that old ID.
	mu.Lock()
	oldProfileBSSID = "any"
	mu.Unlock()
	spec.OldProfile.BSSID = "any"
	spec.DeadlineUptime = deadline()
	wildcard, err := startDetachedParentGuardWith(exe, []string{"-test.run=^TestDetachedGuardHelperProcess$"}, spec)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	rejoinedCandidate = true
	mu.Unlock()
	if err := wildcard.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	exact := !rejoinedCandidate && roams == 1 && selectOld == 2 && removeCalls == 0
	mu.Unlock()
	if !exact {
		t.Fatal("guard accepted old network ID while still on failed candidate")
	}

	// Reuse the fake supplicant for another expiry. A foreign actor replacing
	// the target profile ID must prevent the detached guard from selecting or
	// deleting any profile.
	spec.DeadlineUptime = deadline()
	foreignGuard, err := startDetachedParentGuardWith(exe, []string{"-test.run=^TestDetachedGuardHelperProcess$"}, spec)
	if err != nil {
		t.Fatal(err)
	}
	defer foreignGuard.Disarm()
	mu.Lock()
	current = "1"
	targetProfileBSSID = "02:aa:bb:cc:dd:ee"
	mu.Unlock()
	time.Sleep(800 * time.Millisecond)
	mu.Lock()
	gotID, calls, removes := current, selectOld, removeCalls
	mu.Unlock()
	if gotID != "1" || calls != 2 || removes != 0 {
		t.Fatalf("foreign profile was modified: id=%s selects=%d removes=%d", gotID, calls, removes)
	}
}

func TestGuardRejectsAmbiguousSelection(t *testing.T) {
	s := ParentRollbackSpec{Old: oldParent, OldID: "0", TargetID: "1",
		OldProfile: parentProfileFingerprint{BSSID: "any"}, NewProfile: parentProfileFingerprint{BSSID: formatCandidateMAC(newParent.BSSID)}}
	list := "network id / ssid / bssid / flags\n0\tmesh\tany\t[DISABLED]\n1\tmesh\t" + s.NewProfile.BSSID + "\t\n"
	for _, foreign := range []string{list + "2\tother\tany\t\n", strings.Replace(list, "[DISABLED]", "", 1),
		strings.Replace(list, s.NewProfile.BSSID, "any", 1), strings.TrimSuffix(list, "\n") + "[DISABLED]\n"} {
		if onlyGuardTargetSelected(foreign, s) {
			t.Fatalf("accepted %q", foreign)
		}
	}
}

func TestParentReturnRequiresOriginalBSS(t *testing.T) {
	foreign := "id=0\nssid=mesh\nbssid=02:00:00:00:77:00\nfreq=5180\nwpa_state=COMPLETED\n"
	read := func(cmd string, timeout time.Duration) (string, error) {
		if cmd != "STATUS" {
			t.Fatalf("unexpected action on unrelated AP: %q", cmd)
		}
		return foreign, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := awaitParentReturn(ctx, read, "", "0", oldParent, "1", newParent); err == nil {
		t.Fatal("accepted a different AP on the original network ID")
	}
}
