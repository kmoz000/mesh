//go:build linux

package backhaul

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

func shortSupplicantSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wms-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove socket directory: %v", err)
		}
	})
	return filepath.Join(dir, "supplicant")
}

// Exercise the status adapter across a two-link loss/return sequence. This
// models supplicant replies, not RF forwarding; the router traffic gate still
// needs a real two-link association and a fault trial.
func TestMLOStatusAdapterLinkLossReturnSequence(t *testing.T) {
	type replies struct{ first, second string }
	const (
		complete0   = "bssid=02:03:7f:12:cd:ce\nfreq=6595\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
		complete1   = "bssid=02:03:7f:12:56:57\nfreq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
		associated0 = "bssid=02:03:7f:12:cd:ce\nfreq=6595\nwpa_state=ASSOCIATED\n"
		associated1 = "bssid=02:03:7f:12:56:57\nfreq=5955\nwpa_state=ASSOCIATED\n"
		down        = "wpa_state=DISCONNECTED\n"
	)
	path := shortSupplicantSocketPath(t)
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	var current atomic.Value
	current.Store(replies{complete0, associated1})
	commands := make(chan string, 16)
	go func() {
		var buf [256]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			state := current.Load().(replies)
			reply := "FAIL\n"
			switch cmd {
			case "IFNAME=wmbhml0 STATUS":
				reply = state.first
			case "IFNAME=wmbhml1 STATUS":
				reply = state.second
			}
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	cfg := mloTestConfig()
	cfg.GlobalCtrl = path
	g, err := hostapd.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m := &MLO{cfg: cfg, g: g}
	defer m.Detach()
	for _, step := range []struct {
		name    string
		replies replies
		primary string
		active  int
	}{
		{"both up", replies{complete0, associated1}, "wmbhml0", 2},
		{"first lost", replies{down, complete1}, "wmbhml1", 1},
		{"first returned", replies{associated0, complete1}, "wmbhml1", 2},
		{"second lost", replies{complete0, down}, "wmbhml0", 1},
		{"both lost", replies{down, down}, "", 0},
	} {
		t.Run(step.name, func(t *testing.T) {
			current.Store(step.replies)
			st, err := m.State()
			if err != nil || st.Primary != step.primary || len(st.Active) != step.active {
				t.Fatalf("state=%+v err=%v; want primary=%q active=%d", st, err, step.primary, step.active)
			}
		})
	}
	if len(commands) != 10 {
		t.Fatalf("sent %d status requests; want 10", len(commands))
	}
	for len(commands) > 0 {
		cmd := <-commands
		if cmd != "IFNAME=wmbhml0 STATUS" && cmd != "IFNAME=wmbhml1 STATUS" {
			t.Fatalf("status sequence mutated supplicant: %q", cmd)
		}
	}
}

func TestMLOStatePreservesSurvivingLinkWhenPartnerStatusFails(t *testing.T) {
	completed0 := "bssid=02:03:7f:12:56:57\nfreq=6595\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
	completed1 := "bssid=02:03:7f:12:56:57\nfreq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
	for _, tc := range []struct {
		name, link0, link1, primary string
		wantErr                     bool
	}{
		{"missing first link", "FAIL\n", completed1, "wmbhml1", false},
		{"missing second link", completed0, "FAIL\n", "wmbhml0", false},
		{"unresponsive first link", "", completed1, "wmbhml1", false},
		{"both links missing", "FAIL\n", "FAIL\n", "", true},
		{"rejoining with missing partner", "wpa_state=SCANNING\n", "FAIL\n", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := shortSupplicantSocketPath(t)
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
					switch string(buf[:n]) {
					case "IFNAME=wmbhml0 STATUS":
						reply = tc.link0
					case "IFNAME=wmbhml1 STATUS":
						reply = tc.link1
					}
					if reply != "" {
						_, _ = server.WriteToUnix([]byte(reply), peer)
					}
				}
			}()
			cfg := mloTestConfig()
			cfg.GlobalCtrl = path
			g, err := hostapd.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			m := &MLO{cfg: cfg, g: g}
			defer m.Detach()
			st, err := m.State()
			if (err != nil) != tc.wantErr || st.Primary != tc.primary {
				t.Fatalf("state=%+v err=%v, want primary=%q err=%t", st, err, tc.primary, tc.wantErr)
			}
			if st.Primary != "" && (len(st.Active) != 1 || st.Active[0] != tc.primary) {
				t.Fatalf("survivor not active: %+v", st)
			}
			if tc.wantErr && !strings.Contains(err.Error(), "wmbhml") {
				t.Fatalf("error lost link identity: %v", err)
			}
		})
	}
}

func TestAttachMLOInspectsSurvivorWhenPartnerVdevIsAbsent(t *testing.T) {
	path := shortSupplicantSocketPath(t)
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
	cfg := MLOConfig{SSID: "wmesh-mlo", GlobalCtrl: path, Links: []MLOLinkConfig{
		{IfName: "lo"}, {IfName: "wmesh-test-missing-partner"},
	}}
	m, err := AttachMLO(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Detach()
	st, err := m.State()
	if err != nil || st.Primary != "lo" || len(st.Active) != 1 || st.Active[0] != "lo" {
		t.Fatalf("survivor lost during partial adoption: state=%+v err=%v", st, err)
	}
	cfg.Links[0].IfName = "wmesh-test-missing-first"
	if _, err := AttachMLO(cfg); err == nil {
		t.Fatal("adopted MLO with no existing link vdev")
	}
}

// A late status from the failed member has the same textual shape as the
// surviving member's answer. Inject it just as the new query reaches the
// server, including when the radios are using unpinned channel discovery.
func TestMLOLateMemberReplyCannotMaskSurvivor(t *testing.T) {
	path := shortSupplicantSocketPath(t)
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		var stale *net.UnixAddr
		var buf [256]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			switch string(buf[:n]) {
			case "IFNAME=wmbhml0 STATUS":
				stale = peer
			case "IFNAME=wmbhml1 STATUS":
				if stale != nil {
					_, _ = server.WriteToUnix([]byte("wpa_state=DISCONNECTED\n"), stale)
				}
				_, _ = server.WriteToUnix([]byte("bssid=02:03:7f:12:56:57\nfreq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"), peer)
			}
		}
	}()
	cfg := mloTestConfig()
	cfg.GlobalCtrl = path
	for i := range cfg.Links {
		cfg.Links[i].FreqMHz = 0
	}
	g, err := hostapd.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m := &MLO{cfg: cfg, g: g}
	defer m.Detach()
	for i := 0; i < 2; i++ {
		state, err := m.readState(100 * time.Millisecond)
		if err != nil || len(state.Active) != 1 || state.Primary != "wmbhml1" || state.Active[0] != state.Primary {
			t.Fatalf("round %d: state %+v err %v", i, state, err)
		}
	}
}

func TestSharedMLDPhyUsesDriverMembership(t *testing.T) {
	sys := t.TempDir()
	for _, group := range []string{"mld-phy0", "mld-phy1"} {
		if err := os.MkdirAll(filepath.Join(sys, "ieee80211", group), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []struct{ radio, phy, group string }{
		{"wifi0", "phy0", ""}, {"wifi1", "phy1", "mld-phy1"}, {"wifi2", "phy2", "mld-phy1"},
		{"wifi3", "phy3", "mld-phy0"}, {"alias", "phy1", "mld-phy1"}, {"stale", "phy9", "mld-phy9"},
	} {
		base := filepath.Join(sys, "net", entry.radio)
		if err := os.MkdirAll(filepath.Join(base, "phy80211"), 0755); err != nil {
			t.Fatal(err)
		}
		for path, value := range map[string]string{"mldphy_name": entry.group, "phy80211/name": entry.phy} {
			if err := os.WriteFile(filepath.Join(base, path), []byte(value+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if group, err := sharedMLDPhy(sys, []string{"wifi1", "wifi2"}); err != nil || group != "mld-phy1" {
		t.Fatalf("got group %q, error %v", group, err)
	}
	for _, radios := range [][]string{{"wifi0", "wifi1"}, {"wifi1", "wifi3"}, {"wifi1", "alias"}, {"stale", "wifi1"}, {"wifi1", "missing"}, {"wifi1", "../net/wifi2"}} {
		if group, err := sharedMLDPhy(sys, radios); group != "" || err == nil {
			t.Errorf("unexpected MLD group %q for radios %v", group, radios)
		}
	}
}
