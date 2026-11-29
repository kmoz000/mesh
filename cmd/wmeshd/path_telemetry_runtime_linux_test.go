//go:build linux

package main

import (
	"errors"
	"testing"

	"wantasticmesh/internal/pathtelemetry"
)

func TestPathAPSourcesRequireKnownLocalRadio(t *testing.T) {
	socks := []hostapdSock{
		{iface: "ap0", path: "/tmp/ap0"},
		{iface: "unknown", path: "/tmp/unknown"},
		{iface: "bad-index", path: "/tmp/bad-index"},
	}
	for i := 0; i < pathtelemetry.MaxAPBSS+2; i++ {
		socks = append(socks, hostapdSock{iface: "extra", path: "/tmp/extra"})
	}
	sources := pathAPSourcesFor(socks, func(iface string) (int, error) {
		switch iface {
		case "ap0":
			return 2, nil
		case "extra":
			return 3, nil
		case "bad-index":
			return 300, nil
		default:
			return 0, errors.New("no local phy")
		}
	})
	if len(sources) != pathtelemetry.MaxAPBSS+3 || sources[0].radio != 2 || sources[0].read == nil {
		t.Fatalf("sources=%d first=%+v", len(sources), sources[0])
	}
	for _, source := range sources[1:] {
		if source.radio != 3 {
			t.Fatalf("unexpected radio %d", source.radio)
		}
	}
}
