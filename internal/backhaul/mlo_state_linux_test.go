//go:build linux

package backhaul

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestMLOStatePreservesSurvivingLinkWhenPartnerStatusFails(t *testing.T) {
	completed := "bssid=02:03:7f:12:56:57\nfreq=5955\nssid=wmesh-mlo\nwpa_state=COMPLETED\n"
	for _, tc := range []struct {
		name, link0, link1, primary string
		wantErr                     bool
	}{
		{"missing first link", "FAIL\n", completed, "wmbhml1", false},
		{"missing second link", completed, "FAIL\n", "wmbhml0", false},
		{"unresponsive first link", "", completed, "wmbhml1", false},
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
