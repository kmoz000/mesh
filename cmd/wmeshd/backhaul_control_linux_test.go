//go:build linux

package main

import (
	"net"
	"path/filepath"
	"testing"

	"wantasticmesh/internal/backhaul"
)

func TestReconcilePreservesCarrierOnUnrecognizedStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wpa")
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		var buf [256]byte
		for {
			_, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				return
			}
			_, _ = server.WriteToUnix([]byte("FAIL\n"), peer)
		}
	}()
	cfg := backhaul.Config{GlobalCtrl: path, IfName: "lo"}
	link, err := backhaul.Attach(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Detach()
	m := &backhaulManager{cfg: cfg, link: link}
	m.work()
	if m.link != link || !m.downAt.IsZero() || m.wait != backhaulCheck {
		t.Fatal("control error disrupted a link with carrier")
	}
}
