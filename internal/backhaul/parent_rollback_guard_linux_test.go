//go:build linux

package backhaul

import (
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
				if current == "0" {
					reply = "id=0\nssid=mesh\nbssid=" + formatCandidateMAC(oldParent.BSSID) + "\nfreq=5180\nwpa_state=COMPLETED\n"
				} else {
					reply = "id=1\nssid=mesh\nbssid=" + formatCandidateMAC(newParent.BSSID) + "\nfreq=5955\nwpa_state=COMPLETED\n"
				}
			case "GET_NETWORK 0 ssid", "GET_NETWORK 1 ssid":
				reply = "\"mesh\"\n"
			case "GET_NETWORK 0 key_mgmt", "GET_NETWORK 1 key_mgmt":
				reply = "SAE\n"
			case "GET_NETWORK 0 ieee80211w", "GET_NETWORK 1 ieee80211w":
				reply = "2\n"
			case "GET_NETWORK 0 bssid":
				reply = formatCandidateMAC(oldParent.BSSID) + "\n"
			case "GET_NETWORK 1 bssid":
				reply = targetProfileBSSID + "\n"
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
	// Reuse the fake supplicant for a second expiry. A foreign actor replacing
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
	if gotID != "1" || calls != 1 || removes != 0 {
		t.Fatalf("foreign profile was modified: id=%s selects=%d removes=%d", gotID, calls, removes)
	}
}
