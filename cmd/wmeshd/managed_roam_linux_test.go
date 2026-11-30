//go:build linux

package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wantasticmesh/internal/hostapd"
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

func TestManagedAcceptedTargetAttemptHardwareOrdering(t *testing.T) {
	const source = "06:03:7f:12:15:15"
	const target = "0a:03:7f:12:15:15"
	selectB := "WNM: Transition to BSS " + target + " based on BSS Transition Management Request (old BSSID " + source + " after_new_scan=0)"
	accepted := "WNM: Send BSS Transition Management Response to " + source + " dialog_token=12 status=0 reason=0 delay=0"
	trying := "Trying to associate with " + target + " (SSID='camesh-trial-local' freq=2417 MHz)"
	start := time.Now()
	s := &managedSelection{source: source, target: target, targetFreq: 2417}
	if s.observe(selectB, start) || !s.observe(accepted, start.Add(time.Millisecond)) {
		t.Fatal("protected selection not accepted")
	}
	if err := s.observeAttempt(trying, s.accepted.Add(1400*time.Microsecond)); err != nil || !s.targetAttempt {
		t.Fatalf("exact target attempt not recognized: %v", err)
	}
	status := "wpa_state=COMPLETED\nbssid=" + source // QSDK STATUS still reports source.
	if !nativeHandoffPending("SAE", status, source, target, s.targetAttempt) {
		t.Fatal("would disconnect 46 ms after observed native target attempt")
	}
	if got := nativeObservationDeadline(s.accepted, "SAE", false).Sub(s.accepted); got != 400*time.Millisecond {
		t.Fatalf("single TRY_ASSOC got %s initial grace", got)
	}
	if got := nativeObservationDeadline(s.accepted, "SAE", true).Sub(s.accepted); got != 900*time.Millisecond {
		t.Fatalf("four-way progress got %s maximum grace", got)
	}
	if got := nativeObservationDeadline(s.accepted, "FT-SAE", false).Sub(s.accepted); got != 900*time.Millisecond {
		t.Fatalf("FT policy got %s grace", got)
	}
	for _, wrong := range []string{
		"Trying to associate with 02:03:7f:12:15:15 (SSID='camesh-trial-local' freq=2417 MHz)",
		"Trying to associate with " + target + " (SSID='camesh-trial-local' freq=2462 MHz)",
	} {
		fresh := &managedSelection{source: source, target: target, targetFreq: 2417, accepted: time.Now()}
		if err := fresh.observeAttempt(wrong, fresh.accepted.Add(time.Millisecond)); err == nil || fresh.targetAttempt {
			t.Fatalf("foreign target/frequency accepted: %s", wrong)
		}
	}
	stale := &managedSelection{source: source, target: target, targetFreq: 2417, accepted: time.Now()}
	if err := stale.observeAttempt(trying, stale.accepted.Add(nativeAttemptProbe+time.Millisecond)); err != nil || stale.targetAttempt {
		t.Fatal("stale native attempt became current evidence")
	}
	log := bufio.NewReader(strings.NewReader("1795997022.355: csta24: " + trying + "\n"))
	current := &managedSelection{source: source, target: target, targetFreq: 2417, accepted: time.Now()}
	partial := ""
	if err := watchLogTargetAttempt(log, &partial, current); err != nil || !current.targetAttempt {
		t.Fatalf("private log target attempt not consumed: %v", err)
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

// Wait for a second real datagram before delivering the reply to the first.
// This reproduces hostap's untagged-reply race without timing the producer.
func TestManagedLateDisconnectReplyCannotAnswerStatus(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	path := filepath.Join(t.TempDir(), "sta")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	m := managedStation{ctrl: &managedSocket{path, fi}, id: "0", networkName: "private", stationMAC: mac}
	done := make(chan error, 1)
	go func() {
		server.SetDeadline(time.Now().Add(5 * time.Second))
		var first *net.UnixAddr
		var buf [128]byte
		for _, row := range [][2]string{
			{"DISCONNECT", ""},
			{"STATUS", "address=" + mac + "\nwpa_state=DISCONNECTED"},
			{"GET_NETWORK 0 ssid", "private"},
			{"GET_NETWORK 0 key_mgmt", "SAE"},
			{"GET_NETWORK 0 ieee80211w", "2"},
			{"GET_NETWORK 0 bssid", "FAIL"},
		} {
			n, a, err := server.ReadFromUnix(buf[:])
			if err != nil {
				done <- err
				return
			}
			if string(buf[:n]) != row[0] {
				done <- fmt.Errorf("unexpected request %q", buf[:n])
				return
			}
			if first == nil {
				first = a
				continue
			}
			if row[0] == "STATUS" {
				if _, err := server.WriteToUnix([]byte("OK"), first); err == nil || a.Name == first.Name {
					done <- errors.New("late acknowledgement reachable on current request")
					return
				}
			}
			if _, err := server.WriteToUnix([]byte(row[1]), a); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	err = m.disconnect()
	if serveErr := <-done; serveErr != nil {
		t.Fatal(serveErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}

type managedCtrlFunc func(string, time.Duration) (string, error)

func (f managedCtrlFunc) Request(cmd string, t time.Duration) (string, error) { return f(cmd, t) }

func TestManagedDisconnectForeignOrRejected(t *testing.T) {
	for _, c := range []struct {
		name, reply, status, want string
		err                       error
	}{
		{"explicit failure", "FAIL", "", "disconnect refused", nil},
		{"transport error", "", "", "disconnect request", hostapd.ErrClosed},
		{"wrong interface", "", "address=02:00:00:00:00:02\nwpa_state=DISCONNECTED", "station identity", hostapd.ErrTimeout},
		{"wrong network", "", "address=02:00:00:00:00:01\nid=1\nwpa_state=DISCONNECTED", "another profile", hostapd.ErrTimeout},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := managedStation{stationMAC: "02:00:00:00:00:01", id: "0", ctrl: managedCtrlFunc(func(cmd string, timeout time.Duration) (string, error) {
				switch cmd {
				case "DISCONNECT":
					if timeout <= 590*time.Millisecond {
						t.Fatal("too short for observed device")
					}
					return c.reply, c.err
				case "STATUS":
					if c.status != "" {
						return c.status, nil
					}
				}
				t.Fatalf("unexpected command %q", cmd)
				return "", nil
			})}
			err := m.disconnect()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestManagedRecoveryLetsNativeFTSAEComplete(t *testing.T) {
	const source = "02:00:00:00:00:00"
	const target = "02:00:00:00:01:00"
	const station = "02:00:00:00:02:00"
	reads, writes := 0, 0
	m := managedStation{id: "0", ssid: "vlab-roam", networkName: "\"vlab-roam\"", stationMAC: station, akm: "FT-SAE"}
	m.ctrl = managedCtrlFunc(func(cmd string, _ time.Duration) (string, error) {
		switch cmd {
		case "GET_NETWORK 0 ssid":
			return "\"vlab-roam\"", nil
		case "GET_NETWORK 0 key_mgmt":
			return "FT-SAE", nil
		case "GET_NETWORK 0 ieee80211w":
			return "2", nil
		case "GET_NETWORK 0 bssid":
			return "FAIL", nil
		case "STATUS":
			reads++
			bssid := source
			if reads >= 3 {
				bssid = target
			}
			return "wpa_state=COMPLETED\nid=0\naddress=" + station + "\nssid=vlab-roam\nkey_mgmt=FT-SAE\npmf=2\nbssid=" + bssid, nil
		default:
			writes++
			return "FAIL", nil
		}
	})
	if err := m.recover("", source, target, &managedSelection{accepted: time.Now()}, nil); err != nil {
		t.Fatal(err)
	}
	if writes != 0 || reads != 3 {
		t.Fatalf("native handoff reads=%d mutations=%d", reads, writes)
	}
}

func TestManagedNativeGraceFollowsSuiteAndProgress(t *testing.T) {
	const source = "02:00:00:00:00:00"
	for _, tc := range []struct {
		name, akm, state, bssid string
		observed, pending       bool
	}{
		{"healthy SAE source", "SAE", "COMPLETED", source, false, false},
		{"observed SAE attempt while old status lingers", "SAE", "COMPLETED", source, true, true},
		{"healthy FT source", "FT-SAE", "COMPLETED", source, false, true},
		{"SAE authenticating without evidence", "SAE", "AUTHENTICATING", source, false, false},
		{"SAE target associating", "SAE", "ASSOCIATING", "02:00:00:00:01:00", false, true},
		{"FT target associating", "FT-SAE", "ASSOCIATING", "02:00:00:00:01:00", false, true},
		{"observed disconnected handoff", "SAE", "DISCONNECTED", source, true, true},
		{"disconnected without evidence", "FT-SAE", "DISCONNECTED", source, false, false},
		{"unknown state", "SAE", "", source, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := "wpa_state=" + tc.state + "\nbssid=" + tc.bssid
			if got := nativeHandoffPending(tc.akm, status, source, "02:00:00:00:01:00", tc.observed); got != tc.pending {
				t.Fatalf("pending=%v want %v", got, tc.pending)
			}
		})
	}
}

func TestManagedObservesSAETargetHandshake(t *testing.T) {
	const source = "02:00:00:00:00:00"
	const target = "02:00:00:00:01:00"
	const station = "02:00:00:00:02:00"
	status := "id=0\naddress=" + station + "\nssid=mesh\nkey_mgmt=SAE\npmf=2\nbssid=" + target
	for _, tc := range []struct {
		name               string
		states             []string
		grace              time.Duration
		complete, rejected bool
	}{
		{"native success", []string{"4WAY_HANDSHAKE", "COMPLETED"}, 200 * time.Millisecond, true, false},
		{"stalled target permits recovery", []string{"4WAY_HANDSHAKE"}, 0, false, false},
		{"unexpected target state", []string{"UNKNOWN"}, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			m := managedStation{id: "0", ssid: "mesh", stationMAC: station}
			m.ctrl = managedCtrlFunc(func(cmd string, _ time.Duration) (string, error) {
				if cmd != "STATUS" || n >= len(tc.states) {
					t.Fatalf("unexpected request %s at %d", cmd, n)
				}
				state := tc.states[n]
				n++
				return status + "\nwpa_state=" + state, nil
			})
			accepted := time.Now()
			if tc.grace == 0 {
				accepted = accepted.Add(-nativeHandoffGrace)
			}
			ok, err := m.observeNative(source, target, accepted, true)
			if ok != tc.complete || (err != nil) != tc.rejected || n != len(tc.states) {
				t.Fatalf("complete=%v err=%v reads=%d", ok, err, n)
			}
		})
	}
}
