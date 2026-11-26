//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/transport"
)

func mockHostapdSocket(t *testing.T, path string) (*net.UnixConn, <-chan *net.UnixAddr) {
	t.Helper()
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	attached := make(chan *net.UnixAddr, 1)
	go func() {
		var buf [256]byte
		for {
			n, peer, err := conn.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			if string(buf[:n]) == "ATTACH" {
				attached <- peer
			}
			_, _ = conn.WriteToUnix([]byte("OK\n"), peer)
		}
	}()
	return conn, attached
}

func TestHostapdSocketReplacementRefreshesEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ap0")
	loop := transport.NewLoop(time.Second)
	defer loop.Close()
	h := &eventHub{hapd: make(map[string]hostapdEntry)}
	defer h.close()
	h.discover = func() []hostapdSock {
		info, err := os.Lstat(path)
		if err != nil {
			return nil
		}
		return []hostapdSock{{iface: "ap0", path: path, info: info}}
	}
	connected := 0
	h.onStaConnect = func(hostapd.StaEvent) { connected++ }
	if changed := h.refreshHostapd(loop); len(changed.retired) != 0 || len(changed.added) != 0 {
		t.Fatalf("empty initial refresh changed %+v", changed)
	}
	first, firstAttached := mockHostapdSocket(t, path)
	defer first.Close()
	if changed := h.refreshHostapd(loop); len(changed.retired) != 0 || len(changed.added) != 1 {
		t.Fatalf("initial refresh changed %+v", changed)
	}
	old := h.hapd[path].listener
	select {
	case <-firstAttached:
	case <-time.After(time.Second):
		t.Fatal("first listener did not attach")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	second, secondAttached := mockHostapdSocket(t, path)
	defer second.Close()
	changed := h.refreshHostapd(loop)
	if len(changed.retired) != 1 || changed.retired[0] != path || len(changed.added) != 1 || h.hapd[path].listener == old {
		t.Fatalf("socket replacement not observed: changed=%+v", changed)
	}
	var peer *net.UnixAddr
	select {
	case peer = <-secondAttached:
	case <-time.After(time.Second):
		t.Fatal("replacement listener did not attach")
	}
	if _, err := second.WriteToUnix([]byte("<3>AP-STA-CONNECTED aa:bb:cc:dd:ee:ff"), peer); err != nil {
		t.Fatal(err)
	}
	if err := h.hapd[path].listener.Dispatch(); err != nil || connected != 1 {
		t.Fatalf("replacement event: connected=%d error=%v", connected, err)
	}
	h.failed[path] = true
	changed = h.refreshHostapd(loop)
	if len(changed.retired) != 1 || len(changed.added) != 1 {
		t.Fatalf("failed listener not reattached on same socket: %+v", changed)
	}
	select {
	case peer = <-secondAttached:
	case <-time.After(time.Second):
		t.Fatal("failed listener did not reattach")
	}
	if _, err := second.WriteToUnix([]byte("<3>AP-STA-CONNECTED aa:bb:cc:dd:ee:01"), peer); err != nil {
		t.Fatal(err)
	}
	if err := h.hapd[path].listener.Dispatch(); err != nil || connected != 2 {
		t.Fatalf("reattached event: connected=%d error=%v", connected, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	changed = h.refreshHostapd(loop)
	if len(changed.retired) != 1 || len(changed.added) != 0 || len(h.hapd) != 0 || len(h.ifacePath) != 0 {
		t.Fatalf("socket removal not observed: changed=%+v listeners=%d", changed, len(h.hapd))
	}
}

func TestHostapdListenerAddedWhileLoopRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ap1")
	h := &eventHub{hapd: make(map[string]hostapdEntry)}
	defer h.close()
	h.discover = func() []hostapdSock {
		info, err := os.Lstat(path)
		if err != nil {
			return nil
		}
		return []hostapdSock{{iface: "ap1", path: path, info: info}}
	}
	connected := 0
	h.onStaConnect = func(hostapd.StaEvent) { connected++ }
	loop := transport.NewLoop(5 * time.Millisecond)
	var server *net.UnixConn
	defer func() {
		if server != nil {
			server.Close()
		}
	}()
	added := false
	err := loop.Run(time.Now, time.Now().Add(time.Second), func(time.Time) {
		if !added {
			var attached <-chan *net.UnixAddr
			server, attached = mockHostapdSocket(t, path)
			changed := h.refreshHostapd(loop)
			if len(changed.added) != 1 {
				t.Errorf("dynamic refresh did not add listener: %+v", changed)
				loop.Stop()
				return
			}
			peer := <-attached
			if _, err := server.WriteToUnix([]byte("<3>AP-STA-CONNECTED aa:bb:cc:dd:ee:ff"), peer); err != nil {
				t.Error(err)
				loop.Stop()
			}
			added = true
		} else if connected > 0 {
			loop.Stop()
		}
	})
	if err != nil || connected != 1 {
		t.Fatalf("dynamic listener: connected=%d error=%v", connected, err)
	}
}
