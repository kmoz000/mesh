//go:build linux

package backhaul

import (
	"errors"
	"net"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

func TestLateSelectReplyCannotAcknowledgeStatus(t *testing.T) {
	path := shortSupplicantSocketPath(t)
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	c, err := hostapd.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l := &Link{g: c}
	defer l.Detach()
	// The server withholds the reply until the next command is on the wire.
	if err := l.requestOK("SELECT_NETWORK 1", 15*time.Millisecond); !errors.Is(err, hostapd.ErrTimeout) {
		t.Fatalf("expected SELECT timeout, got %v", err)
	}
	done := make(chan error, 1)
	go func() {
		reply, err := l.request("STATUS", time.Second)
		if err == nil && reply != "wpa_state=COMPLETED" {
			err = errors.New("received stale command reply")
		}
		done <- err
	}()
	var buf [128]byte
	server.SetReadDeadline(time.Now().Add(time.Second))
	n, first, err := server.ReadFromUnix(buf[:])
	if err != nil || string(buf[:n]) != "SELECT_NETWORK 1" {
		t.Fatalf("first request %q: %v", buf[:n], err)
	}
	n, second, err := server.ReadFromUnix(buf[:])
	if err != nil || string(buf[:n]) != "STATUS" || second.Name == first.Name {
		t.Fatalf("next request %q reused failed socket or replayed SELECT: %v", buf[:n], err)
	}
	_, _ = server.WriteToUnix([]byte("OK"), first)
	if _, err := server.WriteToUnix([]byte("wpa_state=COMPLETED"), second); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMissingOrReplacedStationAfterStatusError(t *testing.T) {
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		index    int
		wantGone bool
	}{{"lo", lo.Index, false}, {"lo", lo.Index + 1, true}, {"ca-absent-sta", lo.Index, true}, {"lo", 0, false}} {
		l := &Link{cfg: Config{IfName: tc.name}, ifindex: tc.index}
		gone, down := l.CarrierAfterStatusError()
		if gone != tc.wantGone || down {
			t.Fatalf("%s/%d: gone=%t down=%t", tc.name, tc.index, gone, down)
		}
	}
}
