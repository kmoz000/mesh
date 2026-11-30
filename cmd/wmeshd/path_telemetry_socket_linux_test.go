//go:build linux

package main

import (
	"net"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
)

func startPathControlSocket(t *testing.T, path string, replies map[string]string) <-chan string {
	t.Helper()
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	commands := make(chan string, 16)
	go func() {
		var buf [4096]byte
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			reply := replies[cmd]
			if reply == "" {
				reply = "FAIL\n"
			}
			_, _ = server.WriteToUnix([]byte(reply), peer)
		}
	}()
	return commands
}

func TestPathTelemetryReadOnlyControlSockets(t *testing.T) {
	dir := t.TempDir()
	apPath, staPath := filepath.Join(dir, "ap"), filepath.Join(dir, "supplicant")
	apCommands := startPathControlSocket(t, apPath, map[string]string{
		"STATUS":     "bssid=02:01:02:03:04:05\nssid=wmesh-bh\nfreq=6595\n",
		"GET_CONFIG": "bssid=02:01:02:03:04:05\nssid=wmesh-bh\nkey_mgmt=SAE\nsecret=do-not-log\n",
	})
	staCommands := startPathControlSocket(t, staPath, map[string]string{
		"IFNAME=wmbhsta0 STATUS":                "wpa_state=COMPLETED\nbssid=02:01:02:03:04:07\nssid=wmesh-bh\n",
		"IFNAME=wmbhsta0 SCAN_RESULTS":          "bssid / frequency / signal level / flags / ssid\n02:01:02:03:04:06\t6595\t-53\t[WPA2-SAE-CCMP][ESS]\twmesh-bh\n",
		"IFNAME=wmbhsta0 BSS 02:01:02:03:04:06": "bssid=02:01:02:03:04:06\nfreq=6595\nssid=wmesh-bh\nage=1\nflags=[WPA2-SAE-CCMP][ESS]\n",
	})
	link, err := backhaul.Attach(backhaul.Config{IfName: "wmbhsta0", GlobalCtrl: staPath})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Detach()
	cache := newPathTelemetryCache([]pathAPSource{pathAPSourceForSocket(2, apPath)},
		[]pathCandidateSource{{radio: 2, ssid: "wmesh-bh", reader: link}})
	now := time.Now()
	cache.Refresh(now)
	extras, fresh := cache.Snapshot(time.Now())
	if !fresh || extras.NumAPBSS != 1 || extras.NumCandidates != 1 || extras.APBSS[0].Security.PMFKnown || extras.Candidates[0].Security.PMFKnown {
		t.Fatalf("unexpected readback: %+v fresh=%v", extras, fresh)
	}
	var gotAP, gotSTA []string
	for len(apCommands) > 0 {
		gotAP = append(gotAP, <-apCommands)
	}
	for len(staCommands) > 0 {
		gotSTA = append(gotSTA, <-staCommands)
	}
	if !reflect.DeepEqual(gotAP, []string{"STATUS", "GET_CONFIG"}) || !reflect.DeepEqual(gotSTA,
		[]string{"IFNAME=wmbhsta0 STATUS", "IFNAME=wmbhsta0 SCAN_RESULTS", "IFNAME=wmbhsta0 BSS 02:01:02:03:04:06"}) {
		t.Fatalf("unexpected control commands: ap=%q supplicant=%q", gotAP, gotSTA)
	}
}
