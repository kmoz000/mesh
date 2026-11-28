//go:build linux

package main

import (
	"errors"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/nl80211"
)

func TestMLOStartupAdoptsForwardingSingleBeforeJoin(t *testing.T) {
	for _, tc := range []struct {
		name, status    string
		adopt, disjoint bool
	}{
		{"associated fallback", "bssid=02:03:7f:12:cd:ce\nfreq=6595\nssid=wmesh-bh\nwpa_state=COMPLETED\n", true, false},
		{"independent associated fallback", "bssid=02:03:7f:12:cd:ce\nfreq=6595\nssid=wmesh-bh\nwpa_state=COMPLETED\n", true, true},
		{"unverified existing station", "wpa_state=DISCONNECTED\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "supplicant")
			server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			commands := make(chan string, 8)
			go func() {
				var buf [256]byte
				for {
					n, peer, err := server.ReadFromUnix(buf[:])
					if err != nil {
						return
					}
					commands <- string(buf[:n])
					_, _ = server.WriteToUnix([]byte(tc.status), peer)
				}
			}()
			m := &backhaulManager{cfg: backhaul.Config{IfName: "lo", SSID: "wmesh-bh", GlobalCtrl: path}}
			m.mlo.cfg = backhaul.MLOConfig{
				SSID: "wmesh-mlo", GlobalCtrl: path,
				Links: []backhaul.MLOLinkConfig{{IfName: "wmesh-test-absent-0"}, {IfName: "wmesh-test-absent-1"}},
			}
			if tc.disjoint {
				m.mlo.cfg.Links[0].Phy, m.mlo.cfg.Links[1].Phy = 3, 4
			}
			handled, up := m.workMLO()
			if handled != tc.adopt || up != tc.adopt {
				t.Fatalf("workMLO=(%t,%t), adopt=%t", handled, up, tc.adopt)
			}
			if tc.adopt {
				if m.link == nil || m.owned || m.mlo.hold.IsZero() != tc.disjoint {
					t.Fatalf("live fallback was not held: link=%v owned=%t hold=%s", m.link, m.owned, m.mlo.hold)
				}
				m.link.Detach()
			} else if m.link != nil {
				t.Fatal("unverified station was adopted")
			}
			if len(commands) == 0 {
				t.Fatal("supplicant was not queried")
			}
			for len(commands) > 0 {
				if cmd := <-commands; cmd != "IFNAME=lo STATUS" {
					t.Fatalf("startup sent destructive or unexpected command %q", cmd)
				}
			}
		})
	}
}

func TestMLOPromotionRequiresOwnershipOfCurrentSingle(t *testing.T) {
	adopted := &backhaul.Link{}
	m := &backhaulManager{
		cfg:  backhaul.Config{IfName: "wmbhsta0"},
		link: adopted,
	}
	if m.ownsSingleForMLO(adopted) {
		t.Fatal("platform-created wmbhsta0 became teardown-eligible from its name")
	}
	if handled, up := m.workMLO(); handled || up || m.link != adopted || m.gen != 0 {
		t.Fatalf("adopted fallback changed during MLO promotion check: handled=%t up=%t link=%p gen=%d", handled, up, m.link, m.gen)
	}
	m.owned = true
	if !m.ownsSingleForMLO(adopted) {
		t.Fatal("daemon-created current station cannot be promoted")
	}
	if m.ownsSingleForMLO(&backhaul.Link{}) {
		t.Fatal("stale station handle became teardown-eligible")
	}
}

func TestMLORecoveryPreservesAssociatedPartialLink(t *testing.T) {
	partial := backhaul.MLOState{Primary: "wmbhml0", Active: []string{"wmbhml0"}}
	for _, elapsed := range []time.Duration{0, 4 * time.Second, time.Minute} {
		if mloNeedsRejoin(partial, nil, elapsed) {
			t.Fatalf("restarted a surviving primary after %s", elapsed)
		}
	}
}

func TestSingleRadioSharingDeterminesWhetherFallbackCanStandBy(t *testing.T) {
	links := []backhaul.MLOLinkConfig{{Phy: 3}, {Phy: 4}}
	if singleRadioSharedWithMLO(2, links) {
		t.Fatal("dedicated fallback radio was treated as shared")
	}
	for _, phy := range []int{3, 4} {
		if !singleRadioSharedWithMLO(phy, links) {
			t.Fatalf("MLO link radio %d was treated as disjoint", phy)
		}
	}
	if !singleRadioSharedWithMLO(2, nil) {
		t.Fatal("missing MLO configuration was treated as safe for simultaneous stations")
	}
}

func TestDisjointMLOJoinFailurePreservesForwardingFallback(t *testing.T) {
	fallback := &backhaul.Link{}
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta0", SSID: "wmesh-bh"}, link: fallback, owned: true}
	m.mlo.cfg = backhaul.MLOConfig{SSID: "wmesh-mlo", Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml-test0"}, {Phy: 4, IfName: "wmbhml-test1"},
	}}
	// An incomplete MLO config fails before any interface operation. The
	// manager must keep its independent fallback throughout the attempt.
	handled, up := m.workMLO()
	if !handled || up || m.link != fallback || m.mlo.fails != 1 || m.gen != 0 {
		t.Fatalf("failed disjoint join changed fallback: handled=%t up=%t link=%p fails=%d gen=%d",
			handled, up, m.link, m.mlo.fails, m.gen)
	}
	if got := m.statusSnapshot(); !got.up || got.path != "single" {
		t.Fatalf("failed MLO join hid the forwarding fallback: %+v", got)
	}
}

func TestDisjointMLOAttemptWaitsForForeignSixGHzStation(t *testing.T) {
	fallback := &backhaul.Link{} // adopted 5 GHz station, never teardown-eligible
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta1", SSID: "wmesh-bh"}, link: fallback}
	m.mlo.cfg = backhaul.MLOConfig{MLDPhyName: "mld-phy0", SSID: "wmesh-mlo", Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml-test0"}, {Phy: 4, IfName: "wmbhml-test1"},
	}}
	interfaces := []nl80211.Interface{
		{Name: "wmbhsta1", Wiphy: 2, Type: nl80211.InterfaceTypeStation},
		{Name: "wmbhsta0", Wiphy: 3, Type: nl80211.InterfaceTypeStation},
	}
	m.mloInterfaces = func() ([]nl80211.Interface, error) { return interfaces, nil }
	if handled, up := m.workMLO(); handled || up || m.link != fallback || m.mlo.fails != 0 || m.mlo.hold.IsZero() {
		t.Fatalf("occupied MLO radio was attempted or fallback changed: handled=%t up=%t link=%p fails=%d hold=%s",
			handled, up, m.link, m.mlo.fails, m.mlo.hold)
	}
	// Removing the old platform station makes the disjoint attempt eligible;
	// it still must not tear down the associated 5 GHz fallback. The test
	// intentionally omits an SAE password so FormMLO fails before any device
	// operation, proving that the worker passed the occupancy gate.
	interfaces = interfaces[:1]
	m.mlo.hold = time.Time{}
	if handled, up := m.workMLO(); !handled || up || m.link != fallback || m.mlo.fails != 1 || m.gen != 0 {
		t.Fatalf("free disjoint radios did not attempt bounded FormMLO with fallback intact: handled=%t up=%t link=%p fails=%d gen=%d",
			handled, up, m.link, m.mlo.fails, m.gen)
	}
}

func TestDisjointMLOFormsSingleBeforeTryingMLO(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta-missing", SSID: "wmesh-bh"}}
	m.mlo.cfg = backhaul.MLOConfig{SSID: "wmesh-mlo", Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml-test0"}, {Phy: 4, IfName: "wmbhml-test1"},
	}}
	if handled, up := m.workMLO(); handled || up || m.mlo.fails != 0 {
		t.Fatalf("first disjoint attempt skipped fallback: handled=%t up=%t fails=%d", handled, up, m.mlo.fails)
	}
}

func TestDisjointMLODoesNotWaitForeverForMissingFallbackAP(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta-missing", SSID: "wmesh-bh"}}
	m.mlo.cfg = backhaul.MLOConfig{SSID: "wmesh-mlo", Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml-test0"}, {Phy: 4, IfName: "wmbhml-test1"},
	}}
	if handled, up := m.workMLO(); handled || up || !m.mlo.standbyFirstPending {
		t.Fatalf("initial bounded fallback was not scheduled: handled=%t up=%t pending=%t",
			handled, up, m.mlo.standbyFirstPending)
	}
	if got := singleJoinTimeout(true); got != mloInitialStandbyJoinWait || got >= 20*time.Second {
		t.Fatalf("first fallback wait=%s exceeds initial formation budget", got)
	}
	// The incomplete test MLO config fails before interface creation. Seeing
	// that failure proves we reached MLO formation after one fallback attempt.
	if handled, up := m.workMLO(); !handled || up || m.mlo.fails != 1 {
		t.Fatalf("missing standby kept MLO blocked: handled=%t up=%t fails=%d", handled, up, m.mlo.fails)
	}
}

func TestDedicatedStandbyWorkerPreservesUnverifiedAdoptedVdev(t *testing.T) {
	adopted := &backhaul.Link{} // no control socket; association cannot be verified
	m := &backhaulManager{link: adopted, standbyDownAt: time.Now().Add(-backhaulGrace - time.Second)}
	m.maintainStandby()
	if m.link != adopted || m.owned || m.standbyRepairing {
		t.Fatalf("unverified adopted vdev was changed: link=%p owned=%t repairing=%t", m.link, m.owned, m.standbyRepairing)
	}
	if !m.standbyRetryAt.After(time.Now()) {
		t.Fatal("standby retry was not bounded")
	}
}

func TestDedicatedStandbySchedulerOnlyRunsForLiveDisjointMLO(t *testing.T) {
	newManager := func(singlePhy int) *backhaulManager {
		m := &backhaulManager{cfg: backhaul.Config{Phy: singlePhy}, link: &backhaul.Link{}}
		m.mlo.cfg.Links = []backhaul.MLOLinkConfig{{Phy: 3}, {Phy: 4}}
		m.mlo.link = &backhaul.MLO{}
		m.mlo.state.Primary = "wmbhml0"
		return m
	}
	shared := newManager(3)
	shared.maybeMaintainStandby(time.Now())
	if shared.standbyRepairing || !shared.standbyRetryAt.IsZero() {
		t.Fatal("shared radio started a concurrent standby worker")
	}
	disjoint := newManager(2)
	disjoint.maybeMaintainStandby(time.Now())
	deadline := time.Now().Add(2 * time.Second)
	for {
		disjoint.mu.Lock()
		done := !disjoint.standbyRepairing && !disjoint.standbyRetryAt.IsZero()
		disjoint.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("live disjoint MLO did not schedule standby observation")
		}
		time.Sleep(time.Millisecond)
	}
	if disjoint.link == nil {
		t.Fatal("standby observation removed an unverified adopted link")
	}
}

func TestDedicatedStandbyWorkerRestoresRouteOnlyAfterFreshMatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	commands := make(chan string, 4)
	var status atomic.Value
	status.Store("bssid=02:03:7f:12:cd:ce\nfreq=5745\nssid=wmesh-bh\nwpa_state=COMPLETED\n")
	go func() {
		var buf [256]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			commands <- string(buf[:n])
			_, _ = server.WriteToUnix([]byte(status.Load().(string)), peer)
		}
	}()
	cfg := backhaul.Config{IfName: "lo", SSID: "wmesh-bh", ScanFreqMHz: 5745, GlobalCtrl: path}
	link, err := backhaul.Attach(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Detach()
	m := &backhaulManager{cfg: cfg, link: link, downAt: time.Now().Add(-time.Second), standbyDownAt: time.Now().Add(-time.Minute)}
	m.maintainStandby()
	if m.link != link || !m.downAt.IsZero() || !m.standbyDownAt.IsZero() || m.gen != 1 {
		t.Fatalf("fresh standby did not restore selected route: link=%p down=%s standbyDown=%s gen=%d",
			m.link, m.downAt, m.standbyDownAt, m.gen)
	}
	if m.standbyConfirmedLink != link || m.standbyConfirmedAt.IsZero() {
		t.Fatal("fresh Matches result was not cached for standby visibility")
	}
	if len(commands) != 1 || <-commands != "IFNAME=lo STATUS" {
		t.Fatal("standby repair sent a mutating supplicant command")
	}
	status.Store("wpa_state=DISCONNECTED\n")
	m.maintainStandby()
	if m.standbyConfirmedLink != nil || !m.standbyConfirmedAt.IsZero() {
		t.Fatal("failed Matches left a ready standby confirmation cached")
	}
	if m.link != link || len(commands) != 1 || <-commands != "IFNAME=lo STATUS" {
		t.Fatal("failed observation changed a platform-owned standby")
	}
}

func TestFormedStandbyVerificationControlsPublicationAndTeardown(t *testing.T) {
	now := time.Now()
	adopted, formed := &backhaul.Link{}, &backhaul.Link{}
	m := &backhaulManager{cfg: backhaul.Config{IfName: "wmbhsta0"}, link: adopted, downAt: now.Add(-time.Second)}
	replaced, teardown := m.finishFormedStandby(formed, true, now)
	if teardown || replaced != adopted || m.link != formed || !m.owned ||
		m.activeIface() != "wmbhsta0" || m.standbyConfirmedLink != formed {
		t.Fatalf("verified Form tore down adopted vdev or failed ownership transfer: replaced=%p teardown=%t link=%p owned=%t route=%q",
			replaced, teardown, m.link, m.owned, m.activeIface())
	}
	// A failed fresh STATUS after Form must first withdraw any adopted handle
	// for this same vdev, then tell the caller to remove its owned vdev.
	m = &backhaulManager{cfg: backhaul.Config{IfName: "wmbhsta0"}, link: adopted}
	m.standbyConfirmedLink, m.standbyConfirmedAt = adopted, now.Add(-time.Second)
	replaced, teardown = m.finishFormedStandby(formed, false, now)
	if !teardown || replaced != adopted || m.link != nil || m.activeIface() != "" ||
		m.downAt.IsZero() || m.standbyConfirmedLink != nil || !m.standbyConfirmedAt.IsZero() {
		t.Fatalf("unverified Form published a route: replaced=%p teardown=%t link=%p down=%s route=%q",
			replaced, teardown, m.link, m.downAt, m.activeIface())
	}
}

func TestStandbyStatusRequiresRecentConfirmationOfCurrentLink(t *testing.T) {
	now := time.Unix(5000, 0)
	link := &backhaul.Link{}
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, SSID: "single", IfName: "wmbhsta0"}, link: link}
	m.mlo.cfg = backhaul.MLOConfig{SSID: "mlo", Links: []backhaul.MLOLinkConfig{{Phy: 3}, {Phy: 4}}}
	m.mlo.link = &backhaul.MLO{}
	m.mlo.state.Primary = "wmbhml0"
	m.standbyConfirmedLink, m.standbyConfirmedAt = link, now.Add(-2*time.Second)
	s := m.statusSnapshotAt(now)
	if !s.standbyConfigured || !s.standbyReady || s.standbyAgeMs != 2000 {
		t.Fatalf("recent confirmed standby: %+v", s)
	}
	s = m.statusSnapshotAt(now.Add(standbyStatusFreshness + time.Millisecond))
	if s.standbyReady || s.standbyAgeMs != (2*time.Second+standbyStatusFreshness+time.Millisecond).Milliseconds() {
		t.Fatalf("expired confirmation still ready: %+v", s)
	}
	m.standbyConfirmedAt = now
	m.link = &backhaul.Link{}
	s = m.statusSnapshotAt(now)
	if s.standbyReady || s.standbyAgeMs != -1 {
		t.Fatalf("old vdev confirmation transferred to replacement: %+v", s)
	}
	m.link = link
	m.mlo.link = nil
	s = m.statusSnapshotAt(now)
	if s.standbyReady || s.standbyAgeMs != 0 {
		t.Fatalf("single selected path was called standby ready: %+v", s)
	}
	m.mlo.link = &backhaul.MLO{}
	m.cfg.Phy = 3
	s = m.statusSnapshotAt(now)
	if s.standbyConfigured || s.standbyReady || s.standbyAgeMs != -1 {
		t.Fatalf("shared-radio fallback was called concurrent standby: %+v", s)
	}
}

func TestDisjointStartupAdoptsMLOWithMissingPartnerVdev(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		var buf [256]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			reply := "FAIL\n"
			if string(buf[:n]) == "IFNAME=lo STATUS" {
				reply = "bssid=02:03:7f:12:56:57\nfreq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
			}
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta-missing", SSID: "wmesh-bh"}}
	m.mlo.cfg = backhaul.MLOConfig{SSID: "wmesh-mlo", MLDIfName: "test-mld", GlobalCtrl: path, Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "lo"}, {Phy: 4, IfName: "wmesh-test-missing-partner"},
	}}
	if handled, up := m.workMLO(); !handled || !up || m.mlo.link == nil || m.link != nil {
		t.Fatalf("partial survivor not adopted: handled=%t up=%t mlo=%v single=%v", handled, up, m.mlo.link, m.link)
	}
	if got := m.statusSnapshot(); !got.up || got.path != "mlo" || got.primary != "lo" || len(got.activeInterfaces) != 1 {
		t.Fatalf("partial survivor not reported: %+v", got)
	}
	m.mlo.link.Detach()
}

func TestMLORecoveryBoundsFullAssociationLoss(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   backhaul.MLOState
		err     error
		elapsed time.Duration
		want    bool
	}{
		{"short idle transition", backhaul.MLOState{}, nil, 2 * time.Second, false},
		{"idle beyond grace", backhaul.MLOState{}, nil, 3 * time.Second, true},
		{"supplicant rejoining", backhaul.MLOState{Rejoining: true}, nil, 3 * time.Second, false},
		{"supplicant stuck rejoining", backhaul.MLOState{Rejoining: true}, nil, 4 * time.Second, true},
		{"brief supplicant status failure", backhaul.MLOState{}, errors.New("socket closed"), 0, false},
		{"persistent supplicant status failure", backhaul.MLOState{}, errors.New("socket closed"), 3 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mloNeedsRejoin(tc.state, tc.err, tc.elapsed); got != tc.want {
				t.Fatalf("rejoin=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestMLOEstablishedFailureFallsBackAfterOneRejoin(t *testing.T) {
	m := &backhaulManager{}
	m.cfg.IfName = "wmbhsta0"
	m.mlo.cfg.GlobalCtrl = filepath.Join(t.TempDir(), "no-supplicant")
	m.mlo.established = true
	handled, up := m.mloFailed(nil)
	if handled || up || !m.mlo.hold.After(time.Now()) || m.mlo.fails != 0 {
		t.Fatalf("established failure did not select fallback: handled=%t up=%t hold=%s fails=%d", handled, up, m.mlo.hold, m.mlo.fails)
	}

	fresh := &backhaulManager{}
	fresh.cfg.IfName = "wmbhsta0"
	fresh.mlo.cfg.GlobalCtrl = filepath.Join(t.TempDir(), "no-supplicant")
	handled, up = fresh.mloFailed(nil)
	if !handled || up || !fresh.mlo.hold.IsZero() || fresh.mlo.fails != 1 {
		t.Fatalf("initial join should receive a second attempt: handled=%t up=%t hold=%s fails=%d", handled, up, fresh.mlo.hold, fresh.mlo.fails)
	}
}

func TestInitialMLOJoinFailureNeverPublishesUnassociatedRoute(t *testing.T) {
	fallback := &backhaul.Link{}
	m := &backhaulManager{cfg: backhaul.Config{IfName: "wmbhsta0", SSID: "single"}, link: fallback}
	m.mlo.cfg = backhaul.MLOConfig{MLDIfName: "wmbhmld0"}
	failed := &backhaul.MLO{} // no control socket, hence no verified primary
	if handled, up := m.mloFailed(failed); !handled || up {
		t.Fatalf("first failed join: handled=%t up=%t", handled, up)
	}
	if m.mlo.link != nil || m.mlo.fails != 1 || m.activeIface() != "wmbhsta0" {
		t.Fatalf("unverified MLO displaced fallback: link=%p fails=%d selected=%q", m.mlo.link, m.mlo.fails, m.activeIface())
	}
	if m.mloJoined(&backhaul.MLO{}, "up") {
		t.Fatal("unreadable MLO STATUS was published as joined")
	}
	if m.mlo.link != nil || m.activeIface() != "wmbhsta0" {
		t.Fatal("failed join observation changed selected fallback")
	}
}

func TestDisjointMLOFailureDoesNotRouteToStaleStandby(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta0", SSID: "wmesh-bh"}}
	m.link = &backhaul.Link{} // detached standby cannot prove association
	m.mlo.cfg = backhaul.MLOConfig{SSID: "wmesh-mlo", GlobalCtrl: filepath.Join(t.TempDir(), "no-supplicant"), Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml-test0"}, {Phy: 4, IfName: "wmbhml-test1"},
	}}
	m.mlo.established = true
	if handled, up := m.mloFailed(nil); handled || up {
		t.Fatalf("failed MLO was retained: handled=%t up=%t", handled, up)
	}
	if got := m.activeIface(); got != "" {
		t.Fatalf("stale standby selected for route: %q", got)
	}
	if got := m.statusSnapshot(); got.up || got.path != "" {
		t.Fatalf("stale standby reported up: %+v", got)
	}
}

func TestDisjointMLOFailureWaitsForStandbyRepair(t *testing.T) {
	m := &backhaulManager{cfg: backhaul.Config{Phy: 2, IfName: "wmbhsta0", SSID: "wmesh-bh"}}
	m.link = &backhaul.Link{}
	m.standbyRepairing = true
	m.mlo.cfg = backhaul.MLOConfig{SSID: "wmesh-mlo", GlobalCtrl: filepath.Join(t.TempDir(), "no-supplicant"), Links: []backhaul.MLOLinkConfig{
		{Phy: 3, IfName: "wmbhml-test0"}, {Phy: 4, IfName: "wmbhml-test1"},
	}}
	m.mlo.established = true
	if handled, up := m.mloFailed(nil); handled || up {
		t.Fatalf("failed MLO was retained: handled=%t up=%t", handled, up)
	}
	if m.link == nil || m.downAt.IsZero() || m.activeIface() != "" {
		t.Fatalf("repairing standby was prematurely selected: link=%p down=%s iface=%q", m.link, m.downAt, m.activeIface())
	}
}

func TestBackhaulStatusSnapshotPartialMLOAndFallback(t *testing.T) {
	m := &backhaulManager{}
	m.cfg.SSID, m.cfg.IfName = "wmesh-bh", "wmbhsta0"
	m.mlo.cfg = backhaul.MLOConfig{
		SSID: "wmesh-mlo", MLDIfName: "wmbhmld0",
		Links: []backhaul.MLOLinkConfig{{IfName: "wmbhml0"}, {IfName: "wmbhml1"}},
	}
	m.mlo.link = &backhaul.MLO{}
	m.link = &backhaul.Link{} // an independent-radio standby can remain associated
	m.mlo.state = backhaul.MLOState{Primary: "wmbhml0", Active: []string{"wmbhml0"}}
	s := m.statusSnapshot()
	if !s.wanted || !s.up || !s.mloConfigured || s.configuredLinks != 2 ||
		s.path != "mlo" || s.iface != "wmbhmld0" || s.primary != "wmbhml0" ||
		len(s.activeInterfaces) != 1 || s.activeInterfaces[0] != "wmbhml0" {
		t.Fatalf("partial MLO snapshot: %+v", s)
	}
	m.mlo.state.Active[0] = "wmbhml1"
	if s.activeInterfaces[0] != "wmbhml0" {
		t.Fatal("snapshot shares mutable active-link storage")
	}
	m.mlo.link = nil
	s = m.statusSnapshot()
	if !s.up || s.path != "single" || s.iface != "wmbhsta0" ||
		s.configuredLinks != 2 || len(s.activeInterfaces) != 0 || s.primary != "" {
		t.Fatalf("fallback snapshot includes stale MLO membership: %+v", s)
	}
	m.link = nil
	s = m.statusSnapshot()
	if s.up || s.path != "" || len(s.activeInterfaces) != 0 {
		t.Fatalf("disconnected snapshot claims a selected path: %+v", s)
	}
}

func TestMLOFastFallbackNeedsEstablishedFullLossAndConfiguredAP(t *testing.T) {
	joined := backhaul.MLOState{Primary: "wmbhml1", Active: []string{"wmbhml1"}}
	for _, tc := range []struct {
		name                  string
		state                 backhaul.MLOState
		err                   error
		established, fallback bool
		elapsed               time.Duration
		want                  bool
	}{
		{"partial association", joined, nil, true, true, 10 * time.Second, false},
		{"new station", backhaul.MLOState{}, nil, false, true, 2 * time.Second, false},
		{"no fallback AP", backhaul.MLOState{}, nil, true, false, 2 * time.Second, false},
		{"brief reconnect", backhaul.MLOState{Rejoining: true}, nil, true, true, 500 * time.Millisecond, false},
		{"unreadable status", backhaul.MLOState{}, errors.New("socket closed"), true, true, 2 * time.Second, false},
		{"full loss", backhaul.MLOState{Rejoining: true}, nil, true, true, time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mloFastFallbackDue(tc.state, tc.err, tc.established, tc.fallback, tc.elapsed); got != tc.want {
				t.Fatalf("fast fallback=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestMLOFastFallbackRequiresLiveDedicatedStandby(t *testing.T) {
	if !mloFastFallbackReady(true, nil) {
		t.Fatal("shared-radio fallback was incorrectly treated as a missing standby")
	}
	if mloFastFallbackReady(false, nil) || mloFastFallbackReady(false, &backhaul.Link{}) {
		t.Fatal("missing or detached dedicated standby was accepted")
	}
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	var status atomic.Value
	status.Store("bssid=02:03:7f:12:cd:ce\nfreq=5955\nssid=wmesh-bh\nwpa_state=COMPLETED\n")
	commands := make(chan string, 2)
	go func() {
		var buf [256]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			commands <- string(buf[:n])
			_, _ = server.WriteToUnix([]byte(status.Load().(string)), peer)
		}
	}()
	single, err := backhaul.Attach(backhaul.Config{IfName: "lo", SSID: "wmesh-bh", GlobalCtrl: path})
	if err != nil {
		t.Fatal(err)
	}
	defer single.Detach()
	if !mloFastFallbackReady(false, single) {
		t.Fatal("confirmed dedicated standby was rejected")
	}
	status.Store("wpa_state=DISCONNECTED\n")
	if mloFastFallbackReady(false, single) {
		t.Fatal("disconnected dedicated standby was accepted")
	}
	for i := 0; i < 2; i++ {
		if cmd := <-commands; cmd != "IFNAME=lo STATUS" {
			t.Fatalf("unexpected standby command %q", cmd)
		}
	}
}
