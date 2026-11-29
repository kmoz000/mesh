//go:build linux

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/pathtelemetry"
)

var errOwnedAPConfig = errors.New("wmeshd: owned AP config unavailable or does not match live BSS")

// readOwnedAPConfig accepts only the private config produced for this exact
// wmeshd AP and a socket created by the same hostapd start. The owner marker
// and sysfs phy binding prevent attributing a vendor-created BSS to wmeshd.
func readOwnedAPConfig(iface, socket, runRoot, netRoot string, uid uint32) (string, error) {
	if (iface != "wmbh0" && iface != "wmbh1") || filepath.Base(socket) != iface {
		return "", errOwnedAPConfig
	}
	instance := "wmeshd-root-ap"
	if iface != "wmbh0" {
		instance += "-" + iface
	}
	dir := filepath.Join(runRoot, instance)
	configPath, ownerPath := filepath.Join(dir, "hostapd.conf"), filepath.Join(dir, "owner")
	dirInfo, de := os.Lstat(dir)
	confInfo, ce := os.Lstat(configPath)
	ownerInfo, oe := os.Lstat(ownerPath)
	sockInfo, se := os.Lstat(socket)
	if de != nil || ce != nil || oe != nil || se != nil ||
		!dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 ||
		!confInfo.Mode().IsRegular() || confInfo.Mode().Perm() != 0600 ||
		!ownerInfo.Mode().IsRegular() || ownerInfo.Mode().Perm()&0022 != 0 ||
		sockInfo.Mode()&os.ModeSocket == 0 {
		return "", errOwnedAPConfig
	}
	for _, info := range []os.FileInfo{dirInfo, confInfo, ownerInfo} {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uid {
			return "", errOwnedAPConfig
		}
	}
	// The supervisor renders the config immediately before starting hostapd.
	// Old leftovers or a rewritten config cannot corroborate a live socket.
	delta := sockInfo.ModTime().Sub(confInfo.ModTime())
	if delta < -2*time.Second || delta > 30*time.Second || confInfo.Size() > 4096 || ownerInfo.Size() > 64 {
		return "", errOwnedAPConfig
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil {
		return "", errOwnedAPConfig
	}
	phy, markerIface, ok := strings.Cut(strings.TrimSpace(string(owner)), ":")
	if !ok || markerIface != iface || !strings.HasPrefix(phy, "phy") ||
		strings.Trim(phy[3:], "0123456789") != "" || len(phy) <= 3 {
		return "", errOwnedAPConfig
	}
	linkedPhy, err := os.Readlink(filepath.Join(netRoot, iface, "phy80211"))
	if err != nil || filepath.Base(linkedPhy) != phy {
		return "", errOwnedAPConfig
	}
	conf, err := os.Open(configPath)
	if err != nil {
		return "", errOwnedAPConfig
	}
	defer conf.Close()
	data, err := io.ReadAll(io.LimitReader(conf, 4097))
	if err != nil || len(data) > 4096 {
		return "", errOwnedAPConfig
	}
	return string(data), nil
}

// pathAPSourceForSocket reads an AP already owned by this node. It opens a
// separate short-lived control connection so the event listener is unaffected.
func pathAPSourceForSocket(radio uint8, socket string) pathAPSource {
	return pathAPSource{radio: radio, read: func(timeout time.Duration) (hostapd.APIdentity, error) {
		conn, err := hostapd.Open(socket)
		if err != nil {
			return hostapd.APIdentity{}, err
		}
		defer conn.Close()
		status, err := conn.Request("STATUS", timeout)
		if err != nil {
			return hostapd.APIdentity{}, err
		}
		config, err := conn.Request("GET_CONFIG", timeout)
		if err != nil {
			return hostapd.APIdentity{}, err
		}
		identity, err := hostapd.ParseAPIdentity(status, config, time.Now())
		if err != nil {
			return hostapd.APIdentity{}, err
		}
		// A missing or mismatched owned config leaves PMF explicitly unknown.
		generated, err := readOwnedAPConfig(filepath.Base(socket), socket, "/var/run", "/sys/class/net", 0)
		if err == nil {
			if enriched, err := hostapd.EnrichOwnedPMF(identity, status, generated,
				filepath.Base(socket), filepath.Dir(socket)); err == nil {
				identity = enriched
			}
		}
		return identity, nil
	}, stations: func(bssid [6]byte, timeout time.Duration) ([][6]byte, error) {
		// Station proof is emitted only for a locally owned mesh BSS. A
		// vendor-created or stale socket may still be visible as AP telemetry.
		if _, err := readOwnedAPConfig(filepath.Base(socket), socket, "/var/run", "/sys/class/net", 0); err != nil {
			return nil, err
		}
		conn, err := hostapd.Open(socket)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		identity, err := conn.ReadIdentity(timeout)
		if err != nil || identity.BSSID != bssid {
			return nil, errOwnedAPConfig
		}
		stations, err := conn.Stations(timeout)
		if err != nil {
			return nil, err
		}
		var result [][6]byte
		for i, station := range stations {
			if i >= 16 || len(result) == pathtelemetry.MaxParentStations {
				break
			}
			parsed, err := net.ParseMAC(station)
			if err != nil || len(parsed) != 6 {
				continue
			}
			var mac [6]byte
			copy(mac[:], parsed)
			if !validPathMAC(mac) || mac == bssid {
				continue
			}
			detail, err := conn.Request("STA "+station, timeout)
			if err == nil && authorizedStationFlags(detail) {
				result = append(result, mac)
			}
		}
		return result, nil
	}}
}
