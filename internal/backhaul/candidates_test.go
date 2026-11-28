//go:build linux

package backhaul

import (
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

func TestCandidateCacheRequiresFreshMatchingBSSDetail(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	results := "bssid / frequency / signal level / flags / ssid\n" +
		"02:03:7f:12:dd:df\t6595\t-42\t[WPA2-SAE-CCMP][ESS]\twmesh-bh\n" +
		"02:03:7f:12:dd:de\t6595\t-51\t[WPA2-PSK+SAE-CCMP][ESS]\twmesh-bh\n" +
		"02:03:7f:12:dd:de\t5955\t-53\t[WPA2-SAE-CCMP][ESS]\twmesh-bh\n"
	rows := candidateRows(results, "wmesh-bh", MaxCachedCandidates)
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want deduplicated 2", len(rows))
	}
	row := rows[1]
	base := "bssid=02:03:7f:12:dd:de\nfreq=6595\nssid=wmesh-bh\nage=2\nflags=[WPA2-PSK+SAE-CCMP][ESS]\n"
	c, ok := candidateFromDetail(row, base, now, 5*time.Second)
	if !ok || c.AKMAdvertised != "PSK+SAE" || c.PMFKnown || c.SignalDBm != -51 || c.Age != 2*time.Second || c.ObservedAt != now.Add(-2*time.Second) {
		t.Fatalf("candidate=%+v ok=%v", c, ok)
	}
	for _, detail := range []string{
		strings.Replace(base, "age=2", "age=2375", 1),
		strings.Replace(base, "freq=6595", "freq=5955", 1),
		strings.Replace(base, "ssid=wmesh-bh", "ssid=guest", 1),
		strings.Replace(base, "bssid=02:03:7f:12:dd:de", "bssid=02:03:7f:12:dd:df", 1),
		strings.Replace(base, "age=2\n", "", 1),
	} {
		if got, ok := candidateFromDetail(row, detail, now, 5*time.Second); ok {
			t.Fatalf("accepted stale/mismatched BSS: %+v", got)
		}
	}
}

func TestCachedCandidatesUsesReadOnlyCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	commands := make(chan string, 8)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, peer, err := server.ReadFromUnix(buf)
			if err != nil {
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			var reply string
			switch cmd {
			case "IFNAME=wmbhsta0 STATUS":
				reply = "wpa_state=COMPLETED\nbssid=02:03:7f:12:dd:df\nssid=wmesh-bh\nkey_mgmt=SAE\npmf=2\n"
			case "IFNAME=wmbhsta0 SCAN_RESULTS":
				reply = "bssid / frequency / signal level / flags / ssid\n02:03:7f:12:dd:df\t6595\t-42\t[WPA2-SAE-CCMP][ESS]\twmesh-bh\n02:03:7f:12:dd:de\t6595\t-51\t[WPA2-SAE-CCMP][ESS]\twmesh-bh\n"
			case "IFNAME=wmbhsta0 BSS 02:03:7f:12:dd:de":
				reply = "bssid=02:03:7f:12:dd:de\nfreq=6595\nssid=wmesh-bh\nage=1\nflags=[WPA2-SAE-CCMP][ESS]\n"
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
	defer conn.Close()
	link := &Link{ifpfx: "IFNAME=wmbhsta0 ", g: conn}
	got, err := link.CachedCandidates("wmesh-bh", 5*time.Second)
	if err != nil || len(got) != 1 || got[0].AKMAdvertised != "SAE" || got[0].PMFKnown {
		t.Fatalf("candidates=%+v err=%v", got, err)
	}
	want := []string{"IFNAME=wmbhsta0 STATUS", "IFNAME=wmbhsta0 SCAN_RESULTS", "IFNAME=wmbhsta0 BSS 02:03:7f:12:dd:de"}
	var actual []string
	for len(commands) > 0 {
		actual = append(actual, <-commands)
	}
	if !reflect.DeepEqual(actual, want) {
		t.Fatalf("commands=%q want=%q", actual, want)
	}
}
