//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"wantasticmesh/internal/wmproto"
)

func TestCommissionRequiresIndependentObservationOfEveryEnrolledRelay(t *testing.T) {
	root, node, other := wmproto.NodeID{1}, wmproto.NodeID{2}, wmproto.NodeID{3}
	network := wmproto.NetworkID{1}
	const row = `{"node_id":"02000000000000000000000000000000","station_mac":"02:00:00:00:00:22","bssid":"02:00:00:00:00:11"}`
	second := strings.ReplaceAll(strings.Replace(row, "02000000000000000000000000000000", "03000000000000000000000000000000", 1), ":22", ":33")
	authorized := map[wmproto.NodeID]bool{node: true, other: true}
	check := func(r *rootHostapdReadback, id wmproto.NodeID, ap [6]byte) bool {
		return r.root == root && id == node && r.sta[id] == [6]byte{2, 0, 0, 0, 0, 0x22} && ap == [6]byte{2, 0, 0, 0, 0, 0x11}
	}
	var out bytes.Buffer
	if err := commissionRootStations(strings.NewReader("["+row+"]"), &out, network, root, authorized, check); err != nil {
		t.Fatal(err)
	}
	got, err := parseAdminRootStationBindings(out.Bytes(), network, root, authorized)
	if err != nil || len(got) != 1 || got[node] != [6]byte{2, 0, 0, 0, 0, 0x22} {
		t.Fatalf("unusable administrative mapping: %v, %v", got, err)
	}
	for _, input := range []string{
		"[" + row + "," + second + "]", "[" + row + "," + row + "]", "[]", "[" + row + "][]",
		"[" + strings.Replace(row, "02000000000000000000000000000000", "01000000000000000000000000000000", 1) + "]",
		"[" + strings.Replace(row, "02000000000000000000000000000000", "04000000000000000000000000000000", 1) + "]",
		"[" + strings.Replace(row, ":11", ":22", 1) + "]",
		"[" + strings.Replace(row, ":11", ":12", 1) + "]",
		strings.Repeat(" ", maxRootBindingBytes) + "[" + row + "]",
	} {
		out.Reset()
		if err := commissionRootStations(strings.NewReader(input), &out, network, root, authorized, check); err == nil || out.Len() != 0 {
			t.Fatalf("invalid observations produced a mapping: %v", err)
		}
	}
	out.Reset()
	if err := commissionRootStations(strings.NewReader("["+second+","+row+"]"), &out, network, root, authorized, func(*rootHostapdReadback, wmproto.NodeID, [6]byte) bool { return true }); err != nil {
		t.Fatal(err)
	}
	var doc adminRootStationBinding
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || len(doc.Stations) != 2 || doc.Stations[0].NodeID != "02000000000000000000000000000000" {
		t.Fatal("commissioning order depends on SSH argument order")
	}
}
