//go:build linux

package backhaul

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

type fakeNetworkGuard struct{ state ParentNetworkState }

func (f *fakeNetworkGuard) Capture(string) (ParentNetworkState, error) { return f.state, nil }
func (f *fakeNetworkGuard) Verify(want ParentNetworkState) error {
	if f.state.BridgeMaster != want.BridgeMaster {
		return errors.New("bridge changed")
	}
	return nil
}
func (f *fakeNetworkGuard) Restore(want ParentNetworkState) error { f.state = want; return nil }

type fakeForward struct{ fail bool }

type trialCommandLog struct {
	mu       sync.Mutex
	commands []string
}

func (l *trialCommandLog) add(cmd string) {
	l.mu.Lock()
	l.commands = append(l.commands, cmd)
	l.mu.Unlock()
}

func (l *trialCommandLog) has(cmd string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, got := range l.commands {
		if got == cmd {
			return true
		}
	}
	return false
}

func (f fakeForward) Verify(_ context.Context, _ string, _ ParentAssociation) error {
	if f.fail {
		return errors.New("no forwarding")
	}
	return nil
}

func testOwnedLinkTrial(t *testing.T, noJoin bool) (*OwnedLinkParentTrial, *trialCommandLog, **Link) {
	t.Helper()
	path := shortSupplicantSocketPath(t)
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	var mu sync.Mutex
	current := oldParent
	currentID := "0"
	commands := &trialCommandLog{}
	go func() {
		var buf [512]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := strings.TrimPrefix(string(buf[:n]), "IFNAME=mesh0 ")
			mu.Lock()
			commands.add(cmd)
			var reply string
			switch {
			case cmd == "STATUS":
				reply = "bssid=" + formatCandidateMAC(current.BSSID) + "\nssid=mesh\nfreq=" +
					map[string]string{"0": "5180", "1": "5955"}[currentID] + "\nid=" + currentID + "\nwpa_state=COMPLETED\n"
			case cmd == "GET_NETWORK "+currentID+" ssid":
				reply = "\"mesh\"\n"
			case cmd == "GET_NETWORK "+currentID+" key_mgmt":
				reply = "SAE\n"
			case cmd == "GET_NETWORK "+currentID+" ieee80211w":
				reply = "2\n"
			case cmd == "GET_NETWORK "+currentID+" bssid":
				reply = formatCandidateMAC(current.BSSID)
			case cmd == "ADD_NETWORK":
				reply = "1\n"
			case cmd == "SELECT_NETWORK 1":
				if !noJoin {
					current, currentID = newParent, "1"
				}
				reply = "OK\n"
			case cmd == "SELECT_NETWORK 0":
				current, currentID = oldParent, "0"
				reply = "OK\n"
			default:
				reply = "OK\n"
			}
			mu.Unlock()
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	conn, err := hostapd.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	link := &Link{cfg: Config{IfName: "mesh0", SSID: "mesh", SAEPassword: "dummy", GlobalCtrl: path,
		BSSID: formatCandidateMAC(oldParent.BSSID), ScanFreqMHz: 5180},
		netID: "0", ifpfx: "IFNAME=mesh0 ", g: conn}
	selected := link
	network := &fakeNetworkGuard{state: ParentNetworkState{Interface: "mesh0", BridgeMaster: "br-lan"}}
	trial, err := NewOwnedLinkParentTrial(link, network, fakeForward{}, func(oldLink, newLink *Link) error {
		if selected != oldLink {
			return errors.New("wrong selected link")
		}
		selected = newLink
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return trial, commands, &selected
}

func TestOwnedLinkParentTrialProfileAndPromotion(t *testing.T) {
	trial, commands, selected := testOwnedLinkTrial(t, false)
	result := RunParentTrial(trial, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if !result.Applied {
		t.Fatalf("trial=%+v", result)
	}
	newLink := *selected
	if newLink.netID != "1" || newLink.cfg.BSSID != formatCandidateMAC(newParent.BSSID) ||
		trial.link.netID != "0" {
		t.Fatalf("promotion new=%+v", newLink)
	}
	trial.FinishApplied()
	defer newLink.Detach()
	want := []string{"ADD_NETWORK", "SET_NETWORK 1 bssid " + formatCandidateMAC(newParent.BSSID),
		"SET_NETWORK 1 scan_freq 5955", "SELECT_NETWORK 1"}
	for _, command := range want {
		if !commands.has(command) {
			t.Fatalf("missing %q", command)
		}
	}
}

func TestCurrentParentAssociationRequiresUnchangedOwnedSecurity(t *testing.T) {
	for _, tc := range []struct {
		name, keyMgmt, pmf, lock string
		wantOK                   bool
	}{
		{"SAE with required PMF", "SAE", "2", "any", true},
		{"unset lock listed as any", "SAE", "2", "FAIL", true},
		{"PSK downgrade", "WPA-PSK", "2", "any", false},
		{"optional PMF", "SAE", "1", "any", false},
		{"unknown PMF", "SAE", "", "any", false},
		{"foreign BSSID lock", "SAE", "2", "02:01:02:03:04:07", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := shortSupplicantSocketPath(t)
			server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { server.Close() })
			go func() {
				var buf [512]byte
				for {
					n, peer, err := server.ReadFromUnix(buf[:])
					if err != nil {
						return
					}
					cmd := strings.TrimPrefix(string(buf[:n]), "IFNAME=mesh0 ")
					var reply string
					switch cmd {
					case "STATUS":
						reply = "bssid=02:01:02:03:04:05\nssid=mesh\nfreq=5180\nid=0\nwpa_state=COMPLETED\n"
					case "GET_NETWORK 0 ssid":
						reply = "\"mesh\"\n"
					case "GET_NETWORK 0 key_mgmt":
						reply = tc.keyMgmt + "\n"
					case "GET_NETWORK 0 ieee80211w":
						reply = tc.pmf + "\n"
					case "LIST_NETWORKS":
						reply = "network id / ssid / bssid / flags\n0\tmesh\tany\t[CURRENT]\n"
					case "GET_NETWORK 0 bssid":
						reply = tc.lock + "\n"
					default:
						reply = "FAIL\n"
					}
					_, _ = server.WriteToUnix([]byte(reply), peer)
				}
			}()
			conn, err := hostapd.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { conn.Close() })
			link := &Link{cfg: Config{IfName: "mesh0", SSID: "mesh", SAEPassword: "key"},
				netID: "0", ifpfx: "IFNAME=mesh0 ", g: conn}
			a, err := link.CurrentParentAssociation()
			if (err == nil) != tc.wantOK {
				t.Fatalf("association=%+v err=%v wantOK=%v", a, err, tc.wantOK)
			}
			if tc.wantOK && a.BSSID != ([6]byte{2, 1, 2, 3, 4, 5}) {
				t.Fatalf("wrong current BSSID: %x", a.BSSID)
			}
		})
	}
}

func TestOwnedLinkParentTrialTimerRestoresOldProfile(t *testing.T) {
	trial, commands, _ := testOwnedLinkTrial(t, true)
	result := RunParentTrial(trial, ParentTrialTarget{Association: newParent, Deadline: 25 * time.Millisecond})
	if result.Applied || !result.Restored || result.ObservedBSSID != oldParent.BSSID {
		t.Fatalf("timeout result=%+v", result)
	}
	for _, want := range []string{"SELECT_NETWORK 0", "REMOVE_NETWORK 1"} {
		if !commands.has(want) {
			t.Fatalf("missing rollback %q", want)
		}
	}
}

func TestOwnedLinkParentTrialPromotionFailureRollsBack(t *testing.T) {
	trial, commands, _ := testOwnedLinkTrial(t, false)
	trial.promote = func(*Link, *Link) error { return errors.New("manager refused promotion") }
	result := RunParentTrial(trial, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if result.Applied || !result.Restored || result.Cause == nil || !commands.has("SELECT_NETWORK 0") {
		t.Fatalf("promotion failure did not restore old parent: %+v", result)
	}
}

func TestOwnedLinkParentTrialRequiresDetachedGuardBeforeSelect(t *testing.T) {
	trial, commands, _ := testOwnedLinkTrial(t, false)
	trial.RequireDetachedRollback(time.Second)
	result := RunParentTrial(trial, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if result.Applied || !result.Restored || result.Cause == nil ||
		commands.has("SELECT_NETWORK 1") || !commands.has("SELECT_NETWORK 0") {
		t.Fatalf("guard arm failure did not prevent target selection: %+v", result)
	}
}

func TestOwnedLinkParentTrialRejectsChangedCurrentBeforeJoin(t *testing.T) {
	trial, commands, _ := testOwnedLinkTrial(t, false)
	trial.RequireOldBSSID([6]byte{2, 9, 9, 9, 9, 9})
	result := RunParentTrial(trial, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if result.Applied || result.Cause == nil || commands.has("ADD_NETWORK") || commands.has("SELECT_NETWORK 1") {
		t.Fatalf("changed current parent reached Join: %+v", result)
	}
}

func TestNetworkRestorePlanPreservesForeignOwnership(t *testing.T) {
	want := ParentNetworkState{Interface: "mesh0", BridgeMaster: "br-lan",
		Addresses: []string{"10.98.98.2/30"}, DefaultRoutes: []string{"-4:default via 10.98.98.1 dev mesh0 metric 100"}}
	got := ParentNetworkState{Interface: "mesh0"}
	commands, err := planParentNetworkRestore(want, got)
	if err != nil || len(commands) != 3 {
		t.Fatalf("repair plan=%v err=%v", commands, err)
	}
	got.Addresses = []string{"10.98.98.9/30"}
	if _, err := planParentNetworkRestore(want, got); err == nil {
		t.Fatal("foreign address accepted")
	}
	got.Addresses = nil
	got.BridgeMaster = "foreign"
	if _, err := planParentNetworkRestore(want, got); err == nil {
		t.Fatal("foreign bridge accepted")
	}
}

func TestMeasureSelectedTrialProfileBeforePromotion(t *testing.T) {
	trial, commands, _ := testOwnedLinkTrial(t, false)
	snapshot, err := trial.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if a, err := trial.ObserveForSample(ctx); err != nil || a != oldParent {
		t.Fatalf("baseline %v %v", a, err)
	}
	if err := trial.Join(ctx, newParent); err != nil {
		t.Fatal(err)
	}
	if a, err := trial.ObserveForSample(ctx); err != nil || a != newParent {
		t.Fatalf("candidate %v %v", a, err)
	}
	if !commands.has("GET_NETWORK 1 ieee80211w") {
		t.Fatal("candidate security was not checked")
	}
	if _, err := trial.link.CurrentParentAssociation(); err == nil {
		t.Fatal("old manager link matched target profile")
	}
	trial.targetID = "9"
	if _, err := trial.ObserveForSample(ctx); err == nil {
		t.Fatal("attributed sample to a foreign profile")
	}
	trial.targetID = "1"
	if err := trial.Restore(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if a, err := trial.ObserveForSample(ctx); err != nil || a != oldParent {
		t.Fatalf("restored %v %v", a, err)
	}
}
