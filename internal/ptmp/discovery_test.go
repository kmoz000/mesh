package ptmp

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverHostapdSockets(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "ptmp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "var", "run", "hostapd-wifi0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ath1", "ath0", "global"} {
		ln, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unixgram"})
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
	}
	got, err := Discover(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "ath0" || got[1].Name != "ath1" {
		t.Fatalf("discovery=%+v", got)
	}
	got, err = Discover(root, []string{"ath1"})
	if err != nil || len(got) != 1 || got[0].Name != "ath1" {
		t.Fatalf("filtered discovery=%+v err=%v", got, err)
	}
	if _, err := Discover(root, []string{"missing"}); err == nil {
		t.Fatal("missing requested interface accepted")
	}
}
