//go:build linux

package backhaul

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"wantasticmesh/internal/hostapd"
)

func TestSeesFreshRejectsCachedMLOBeforePromotion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supplicant")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	commands := make(chan string, 4)
	go func() {
		var buf [256]byte
		bssQueries := 0
		for {
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			var reply string
			switch cmd {
			case "IFNAME=wmbhsta0 SCAN_RESULTS":
				reply = "bssid / frequency / signal level / flags / ssid\n02:03:7f:12:42:45\t6595\t-42\t[SAE][ESS]\twmesh-mlo\n"
			case "IFNAME=wmbhsta0 BSS 02:03:7f:12:42:45":
				age := 140
				if bssQueries > 0 {
					age = 2
				}
				bssQueries++
				reply = fmt.Sprintf("bssid=02:03:7f:12:42:45\nfreq=6595\nssid=wmesh-mlo\nage=%d\n", age)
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
	link := &Link{g: conn, ifpfx: "IFNAME=wmbhsta0 "}
	if seen, err := link.SeesFresh("wmesh-mlo", []int{6595, 5955}, 5); err != nil || seen {
		t.Fatalf("stale cached BSS: seen=%t err=%v", seen, err)
	}
	if seen, err := link.SeesFresh("wmesh-mlo", []int{6595, 5955}, 5); err != nil || !seen {
		t.Fatalf("fresh BSS: seen=%t err=%v", seen, err)
	}
	for i := 0; i < 4; i++ {
		cmd := <-commands
		if !strings.HasPrefix(cmd, "IFNAME=wmbhsta0 ") {
			t.Fatalf("unexpected control command %q", cmd)
		}
	}
}
