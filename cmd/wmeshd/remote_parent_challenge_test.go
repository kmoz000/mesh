package main

import (
	"testing"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

func TestRemoteParentChallengeRequiresPostOutcomeExactProof(t *testing.T) {
	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	child, parentID := wmproto.NodeID{2}, wmproto.NodeID{3}
	boot, exchange := wmproto.BootID{4}, wmproto.ExchangeID{5}
	bssid, sta := [6]byte{2, 1, 2, 3, 4, 5}, [6]byte{2, 6, 7, 8, 9, 10}
	outcomeAt, issuedAt := now.Add(-2*time.Second), now.Add(-time.Second)
	challenge, ok := newRemoteParentChallenge(child, parentID, boot, 8,
		exchange, bssid, sta, outcomeAt, issuedAt)
	if !ok {
		t.Fatal("valid post-outcome challenge rejected")
	}
	parent := controller.Node{ID: parentID, Boot: boot, Sequence: 9,
		LastReport: now, HasPathTelemetry: true}
	parent.PathTelemetry.APBSS[0] = pathtelemetry.APBSS{BSSID: bssid, FrequencyMHz: 5955, SSID: "mesh"}
	parent.PathTelemetry.NumAPBSS = 1
	parent.PathTelemetry.ParentProof = pathtelemetry.ParentProof{Present: true,
		Challenge: exchange, BSSID: bssid, StationMAC: sta, AgeMS: 10}
	bindings := map[wmproto.NodeID][6]byte{child: sta}
	if !challenge.matches(parent, bindings, now) {
		t.Fatal("exact challenged proof rejected")
	}
	if _, ok := newRemoteParentChallenge(child, parentID, boot, 8, exchange,
		bssid, sta, now, now); ok {
		t.Fatal("challenge issued before terminal outcome accepted")
	}
	bad := parent
	bad.PathTelemetry.ParentProof = pathtelemetry.ParentProof{}
	bad.PathTelemetry.ParentStations[0] = pathtelemetry.ParentStation{BSSID: bssid, StationMAC: sta}
	bad.PathTelemetry.NumParentStations = 1
	if challenge.matches(bad, bindings, now) {
		t.Fatal("ordinary cached station sighting accepted as challenged proof")
	}
	bad = parent
	bad.PathTelemetry.ParentProof.Challenge[0]++
	if challenge.matches(bad, bindings, now) {
		t.Fatal("wrong challenge accepted")
	}
	bad = parent
	bad.Sequence = 8
	if challenge.matches(bad, bindings, now) {
		t.Fatal("pre-challenge parent sequence accepted")
	}
	bad = parent
	bad.Boot[0]++
	if challenge.matches(bad, bindings, now) {
		t.Fatal("different parent boot accepted")
	}
	bad = parent
	bad.LastReport = issuedAt.Add(-time.Millisecond)
	if challenge.matches(bad, bindings, now) {
		t.Fatal("pre-challenge parent report accepted")
	}
	if challenge.matches(parent, map[wmproto.NodeID][6]byte{}, now) {
		t.Fatal("unbound child station accepted")
	}
}
