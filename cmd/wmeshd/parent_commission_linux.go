//go:build linux

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

// The administrator obtains each tuple on the relay's trusted management
// connection. The root independently verifies its own AP and enrolled peers.
type commissioningStation struct {
	stationBindingEntry
	BSSID string `json:"bssid"`
}

func observeCommissionStation(r *rootHostapdReadback, node wmproto.NodeID, bssid [6]byte) bool {
	_, ok := r.Observe(node, r.root, bssid, time.Now())
	return ok
}

func commissionRootStations(in io.Reader, out io.Writer, network wmproto.NetworkID, root wmproto.NodeID,
	authorized map[wmproto.NodeID]bool, observe func(*rootHostapdReadback, wmproto.NodeID, [6]byte) bool) error {
	raw, err := io.ReadAll(io.LimitReader(in, maxRootBindingBytes+1))
	if err != nil || len(raw) > maxRootBindingBytes {
		return errors.New("invalid commissioning input size")
	}
	var rows []commissioningStation
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&rows) != nil || dec.Decode(new(any)) != io.EOF || len(rows) == 0 || len(rows) > controller.MaxAgents {
		return errors.New("invalid station observations")
	}
	doc := adminRootStationBinding{Schema: adminRootStationSchema, NetworkID: hex.EncodeToString(network[:]), RootID: hex.EncodeToString(root[:])}
	for _, row := range rows {
		doc.Stations = append(doc.Stations, row.stationBindingEntry)
	}
	bindings, err := parseStationBindingEntries(doc.Stations)
	if err != nil {
		return err
	}
	readback := &rootHostapdReadback{root: root, sta: bindings}
	for i, row := range rows {
		var id wmproto.NodeID
		if decodeFixedHex(id[:], row.NodeID) != nil || id == root || !authorized[id] {
			return errors.New("commissioning requires an enrolled relay")
		}
		ap, err := net.ParseMAC(row.BSSID)
		if err != nil || len(ap) != 6 || !validPathMAC([6]byte(ap)) || [6]byte(ap) == bindings[id] {
			return errors.New("invalid associated BSSID")
		}
		if !observe(readback, id, [6]byte(ap)) {
			return fmt.Errorf("owned AP %s did not confirm authorized station %s", ap, row.StationMAC)
		}
		mac := bindings[id]
		doc.Stations[i] = stationBindingEntry{NodeID: hex.EncodeToString(id[:]), StationMAC: net.HardwareAddr(mac[:]).String()}
	}
	sort.Slice(doc.Stations, func(i, j int) bool { return doc.Stations[i].NodeID < doc.Stations[j].NodeID })
	return json.NewEncoder(out).Encode(doc)
}
