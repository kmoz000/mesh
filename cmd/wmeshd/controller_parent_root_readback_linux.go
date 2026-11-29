//go:build linux

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/wmproto"
)

// rootStationBinding is an explicit, boot-scoped identity binding installed
// by a trusted provisioner. The control-plane source MAC is deliberately not
// used: a forwarded L2 frame may carry an intermediate node's MAC instead.
type rootStationBinding struct {
	BootID   string `json:"boot_id"`
	Stations []struct {
		NodeID     string `json:"node_id"`
		StationMAC string `json:"station_mac"`
	} `json:"stations"`
}

func parseRootStationBindings(data []byte, boot string) (map[wmproto.NodeID][6]byte, error) {
	var doc rootStationBinding
	if len(data) == 0 || len(data) > maxRootBindingBytes || json.Unmarshal(data, &doc) != nil ||
		doc.BootID == "" || doc.BootID != boot || len(doc.Stations) == 0 ||
		len(doc.Stations) > controller.MaxAgents {
		return nil, errors.New("controller: invalid root station binding")
	}
	out := make(map[wmproto.NodeID][6]byte, len(doc.Stations))
	seenMAC := make(map[[6]byte]bool, len(doc.Stations))
	for _, entry := range doc.Stations {
		var id wmproto.NodeID
		if len(entry.NodeID) != len(id)*2 || len(entry.StationMAC) != 17 ||
			decodeFixedHex(id[:], entry.NodeID) != nil {
			return nil, errors.New("controller: invalid station binding identity")
		}
		parsed, err := net.ParseMAC(entry.StationMAC)
		if err != nil || len(parsed) != 6 {
			return nil, errors.New("controller: invalid station binding MAC")
		}
		var mac [6]byte
		copy(mac[:], parsed)
		if id == (wmproto.NodeID{}) || !validPathMAC(mac) || seenMAC[mac] {
			return nil, errors.New("controller: duplicate or unusable station binding")
		}
		if _, duplicate := out[id]; duplicate {
			return nil, errors.New("controller: duplicate node station binding")
		}
		out[id], seenMAC[mac] = mac, true
	}
	return out, nil
}

const maxRootBindingBytes = 16 * 1024

func decodeFixedHex(dst []byte, value string) error {
	_, err := hex.Decode(dst, []byte(value))
	return err
}

func loadRootStationBindings(path string) (map[wmproto.NodeID][6]byte, error) {
	if path == "" || os.Geteuid() != 0 {
		return nil, errors.New("controller: station binding must be read as root")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("controller: station binding must be a private regular file")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 ||
		st.Size() <= 0 || st.Size() > maxRootBindingBytes {
		return nil, errors.New("controller: station binding must be a private regular file")
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return nil, errors.New("controller: station binding must be root-owned")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRootBindingBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxRootBindingBytes {
		return nil, errors.New("controller: station binding size changed while reading")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil, err
	}
	return parseRootStationBindings(data, strings.TrimSpace(string(boot)))
}

// rootHostapdReadback can verify only an AP hosted by this controller. Remote
// parent APs need an authenticated, independently bound station proof from
// that parent and remain ineligible with this implementation.
type rootHostapdReadback struct {
	root wmproto.NodeID
	sta  map[wmproto.NodeID][6]byte
}

func (r *rootHostapdReadback) CanObserve(node, parent wmproto.NodeID, bssid [6]byte) bool {
	if r == nil || parent != r.root || !validPathMAC(bssid) ||
		r.sta[node] == ([6]byte{}) {
		return false
	}
	_, err := rootOwnedAPSocket(bssid)
	return err == nil
}

func (r *rootHostapdReadback) Observe(node, parent wmproto.NodeID,
	bssid [6]byte, _ time.Time) (time.Time, bool) {
	if !r.CanObserve(node, parent, bssid) {
		return time.Time{}, false
	}
	path, err := rootOwnedAPSocket(bssid)
	if err != nil {
		return time.Time{}, false
	}
	conn, err := hostapd.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer conn.Close()
	identity, err := conn.ReadIdentity(300 * time.Millisecond)
	if err != nil || identity.BSSID != bssid {
		return time.Time{}, false
	}
	stations, err := conn.Stations(300 * time.Millisecond)
	if err != nil {
		return time.Time{}, false
	}
	want := r.sta[node]
	for _, station := range stations {
		mac, err := net.ParseMAC(station)
		if err == nil && bytes.Equal(mac, want[:]) {
			detail, err := conn.Request("STA "+station, 300*time.Millisecond)
			if err == nil && authorizedStationFlags(detail) {
				return time.Now(), true
			}
		}
	}
	return time.Time{}, false
}

func authorizedStationFlags(reply string) bool {
	for _, line := range strings.Split(reply, "\n") {
		if !strings.HasPrefix(line, "flags=") {
			continue
		}
		flags := strings.TrimSpace(strings.TrimPrefix(line, "flags="))
		return strings.Contains(flags, "[AUTH]") &&
			strings.Contains(flags, "[ASSOC]") &&
			strings.Contains(flags, "[AUTHORIZED]")
	}
	return false
}

func rootOwnedAPSocket(bssid [6]byte) (string, error) {
	var matched string
	for _, sock := range discoverHostapdSockets() {
		if sock.iface != "wmbh0" && sock.iface != "wmbh1" {
			continue
		}
		if _, err := readOwnedAPConfig(sock.iface, sock.path, "/var/run", "/sys/class/net", 0); err != nil {
			continue
		}
		conn, err := hostapd.Open(sock.path)
		if err != nil {
			continue
		}
		identity, err := conn.ReadIdentity(300 * time.Millisecond)
		conn.Close()
		if err == nil && identity.BSSID == bssid {
			if matched != "" {
				return "", errors.New("controller: ambiguous local BSSID")
			}
			matched = sock.path
		}
	}
	if matched == "" {
		return "", errors.New("controller: no owned AP has target BSSID")
	}
	return matched, nil
}

var _ parentSideReadback = (*rootHostapdReadback)(nil)
