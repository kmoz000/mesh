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
	"path/filepath"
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
	BootID   string                `json:"boot_id"`
	Stations []stationBindingEntry `json:"stations"`
}

type stationBindingEntry struct {
	NodeID     string `json:"node_id"`
	StationMAC string `json:"station_mac"`
}

// Unlike a boot receipt, this is explicit durable administrative trust.
// Network and root identity bind it to one installation; the current agent
// keystore still determines which of its entries are authorized to act.
type adminRootStationBinding struct {
	Schema    string                `json:"schema"`
	NetworkID string                `json:"network_id"`
	RootID    string                `json:"root_id"`
	Stations  []stationBindingEntry `json:"stations"`
}

const adminRootStationSchema = "wmesh.admin-stations.v1"

func parseRootStationBindings(data []byte, boot string) (map[wmproto.NodeID][6]byte, error) {
	var doc rootStationBinding
	if len(data) == 0 || len(data) > maxRootBindingBytes || json.Unmarshal(data, &doc) != nil ||
		doc.BootID == "" || doc.BootID != boot {
		return nil, errors.New("controller: invalid root station binding")
	}
	return parseStationBindingEntries(doc.Stations)
}

func parseStationBindingEntries(entries []stationBindingEntry) (map[wmproto.NodeID][6]byte, error) {
	if len(entries) == 0 || len(entries) > controller.MaxAgents {
		return nil, errors.New("controller: invalid root station binding count")
	}
	out := make(map[wmproto.NodeID][6]byte, len(entries))
	seenMAC := make(map[[6]byte]bool, len(entries))
	for _, entry := range entries {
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

func parseAdminRootStationBindings(data []byte, network wmproto.NetworkID, root wmproto.NodeID,
	authorized map[wmproto.NodeID]bool) (map[wmproto.NodeID][6]byte, error) {
	if len(data) == 0 || len(data) > maxRootBindingBytes {
		return nil, errors.New("controller: invalid administrative station binding size")
	}
	var doc adminRootStationBinding
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF ||
		doc.Schema != adminRootStationSchema || doc.NetworkID != hex.EncodeToString(network[:]) ||
		doc.RootID != hex.EncodeToString(root[:]) {
		return nil, errors.New("controller: invalid administrative station binding identity or schema")
	}
	bindings, err := parseStationBindingEntries(doc.Stations)
	if err != nil {
		return nil, err
	}
	// Authorization is per relay. An old mapping may outlive its keystore
	// entry; it cannot supply proof or disable a different enrolled relay.
	// Validate the entire mapping for collisions before filtering it.
	for id := range bindings {
		if id == root {
			return nil, errors.New("controller: administrative station binding names the root")
		}
		if !authorized[id] {
			delete(bindings, id)
		}
	}
	if len(bindings) == 0 {
		return nil, errors.New("controller: no authorized administrative station bindings")
	}
	return bindings, nil
}

const maxRootBindingBytes = 16 * 1024

func decodeFixedHex(dst []byte, value string) error {
	_, err := hex.Decode(dst, []byte(value))
	return err
}

func loadRootStationBindings(path string) (map[wmproto.NodeID][6]byte, error) {
	data, err := readRootStationBindingBytes(path)
	if err != nil {
		return nil, err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil, err
	}
	return parseRootStationBindings(data, strings.TrimSpace(string(boot)))
}

func readRootStationBindingBytes(path string) ([]byte, error) {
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
	return data, nil
}

func loadAdminRootStationBindings(path string, network wmproto.NetworkID, root wmproto.NodeID,
	ctrl *controller.Controller) (map[wmproto.NodeID][6]byte, error) {
	if ctrl == nil {
		return nil, errors.New("controller: administrative binding requires authorized agents")
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || parent.Mode().Perm() != 0700 {
		return nil, errors.New("controller: administrative binding directory must be private")
	}
	owner, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return nil, errors.New("controller: administrative binding directory must be root-owned")
	}
	data, err := readRootStationBindingBytes(path)
	if err != nil {
		return nil, err
	}
	return parseAdminRootStationBindings(data, network, root, authorizedParentStations(ctrl))
}

func authorizedParentStations(ctrl *controller.Controller) map[wmproto.NodeID]bool {
	var ids [controller.MaxAgents]wmproto.NodeID
	count := ctrl.Agents(ids[:])
	authorized := make(map[wmproto.NodeID]bool, count)
	for _, id := range ids[:count] {
		authorized[id] = true
	}
	return authorized
}

// rootHostapdReadback can verify only an AP hosted by this controller. Remote
// parent APs need an authenticated, independently bound station proof from
// that parent and remain ineligible with this implementation.
type rootHostapdReadback struct {
	root wmproto.NodeID
	sta  map[wmproto.NodeID][6]byte
}

func (r *rootHostapdReadback) ownedSocket(node, parent wmproto.NodeID, bssid [6]byte) (string, error) {
	if r == nil || parent != r.root || !validPathMAC(bssid) || r.sta[node] == ([6]byte{}) {
		return "", errors.New("no local binding for requested AP and station")
	}
	return rootOwnedAPSocket(bssid)
}

func (r *rootHostapdReadback) CanObserve(node, parent wmproto.NodeID, bssid [6]byte) bool {
	_, err := r.ownedSocket(node, parent, bssid)
	return err == nil
}

func (r *rootHostapdReadback) Observe(node, parent wmproto.NodeID,
	bssid [6]byte, _ time.Time) (time.Time, bool) {
	path, err := r.ownedSocket(node, parent, bssid)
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
