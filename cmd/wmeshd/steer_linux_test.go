//go:build linux

package main

import (
	"net"
	"path/filepath"
	"testing"
)

func stationReplySocket(t *testing.T, path, reply string) *net.UnixConn {
	t.Helper()
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		var buf [256]byte
		for {
			_, peer, err := conn.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			_, _ = conn.WriteToUnix([]byte(reply), peer)
		}
	}()
	return conn
}

func TestFindStationSocketAfterMissedConnectEvent(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "ap-a")
	found := filepath.Join(dir, "ap-z")
	a := stationReplySocket(t, missing, "FAIL\n")
	defer a.Close()
	z := stationReplySocket(t, found, "aa:bb:cc:dd:ee:ff\nflags=[AUTH][ASSOC]\n")
	defer z.Close()
	paths := map[string]string{"z": found, "a": missing}
	mac := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if path, ok := findStationSocket(paths, mac); !ok || path != found {
		t.Fatalf("findStationSocket=(%q,%v), want %q", path, ok, found)
	}
	other := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0x01}
	if path, ok := findStationSocket(paths, other); ok || path != "" {
		t.Fatalf("accepted a different station: %q,%v", path, ok)
	}
}
