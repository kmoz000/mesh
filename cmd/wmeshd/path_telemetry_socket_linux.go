//go:build linux

package main

import (
	"time"

	"wantasticmesh/internal/hostapd"
)

// pathAPSourceForSocket reads an AP already owned by this node. It opens a
// separate short-lived control connection so the event listener is unaffected.
func pathAPSourceForSocket(radio uint8, socket string) pathAPSource {
	return pathAPSource{radio: radio, read: func(timeout time.Duration) (hostapd.APIdentity, error) {
		conn, err := hostapd.Open(socket)
		if err != nil {
			return hostapd.APIdentity{}, err
		}
		defer conn.Close()
		return conn.ReadIdentity(timeout)
	}}
}
