package steering

import (
	"strings"
	"testing"
	"time"
)

func TestBestCandidateRequiresFreshCompatibleReachableBSS(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	policy := CandidatePolicy{CurrentBSSID: [6]byte{2, 1}, SSID: "wmesh-bh", AKM: "SAE", CurrentScore: 400, HaveScore: true,
		MinGain: 80, MaxAge: 5 * time.Second}
	good := BSSObservation{Target: Target{BSSID: [6]byte{2, 3}, OperClass: 134, Channel: 129, PhyType: 15},
		SSID: "wmesh-bh", AKM: "SAE", SeenAt: now.Add(-2 * time.Second), Score: 560, Reachable: true}
	bad := []BSSObservation{
		{Target: Target{BSSID: [6]byte{2, 4}, OperClass: 134, Channel: 129, PhyType: 15}, SSID: "other", AKM: "SAE", SeenAt: now, Score: 900, Reachable: true},
		{Target: Target{BSSID: [6]byte{2, 5}, OperClass: 134, Channel: 129, PhyType: 15}, SSID: "wmesh-bh", AKM: "PSK", SeenAt: now, Score: 900, Reachable: true},
		{Target: Target{BSSID: [6]byte{2, 6}, OperClass: 134, Channel: 129, PhyType: 15}, SSID: "wmesh-bh", AKM: "SAE", SeenAt: now.Add(-6 * time.Second), Score: 900, Reachable: true},
		{Target: Target{BSSID: [6]byte{2, 7}, OperClass: 134, Channel: 129, PhyType: 15}, SSID: "wmesh-bh", AKM: "SAE", SeenAt: now, Score: 900},
		{Target: Target{BSSID: [6]byte{2, 8}, OperClass: 134, Channel: 129, PhyType: 15}, SSID: "wmesh-bh", AKM: "SAE", SeenAt: now, Score: 479, Reachable: true},
	}
	if target, ok := BestCandidate(now, policy, append(bad, good)); !ok || target != good.Target {
		t.Fatalf("BestCandidate=(%+v,%v), want %+v", target, ok, good.Target)
	}
	for _, o := range bad {
		if target, ok := BestCandidate(now, policy, []BSSObservation{o}); ok {
			t.Fatalf("accepted incompatible or weak BSS: %+v", target)
		}
	}
}

func TestBestCandidateDeterministicTieAndMissingInputs(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	p := CandidatePolicy{CurrentBSSID: [6]byte{2, 1}, SSID: "wmesh-bh", AKM: "SAE", HaveScore: true, MinGain: 10, MaxAge: time.Second}
	makeObs := func(mac byte) BSSObservation {
		return BSSObservation{Target: Target{BSSID: [6]byte{2, mac}, OperClass: 134, Channel: 129, PhyType: 15},
			SSID: p.SSID, AKM: p.AKM, SeenAt: now, Score: 50, Reachable: true}
	}
	a, b := makeObs(3), makeObs(4)
	for _, list := range [][]BSSObservation{{b, a}, {a, b}} {
		if target, ok := BestCandidate(now, p, list); !ok || target != a.Target {
			t.Fatalf("tie selection=(%+v,%v)", target, ok)
		}
	}
	p.AKM = ""
	if _, ok := BestCandidate(now, p, []BSSObservation{a}); ok {
		t.Fatal("selected BSS without security identity")
	}
}

func TestTargetedRequestSuggestsWithoutForcedDisconnect(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	sta := [6]byte{2, 1, 2, 3, 4, 5}
	target := Target{BSSID: [6]byte{2, 6, 7, 8, 9, 10}, OperClass: 134, Channel: 129, PhyType: 15}
	policy := CandidatePolicy{CurrentBSSID: [6]byte{2, 1}, SSID: "wmesh-bh", AKM: "SAE", HaveScore: true, MinGain: 10, MaxAge: time.Second}
	obs := []BSSObservation{{Target: target, SSID: "wmesh-bh", AKM: "SAE", SeenAt: now, Score: 50, Reachable: true}}
	req, ok := PlanTargetedRequest(now, sta, policy, obs)
	if !ok {
		t.Fatal("fresh compatible candidate rejected")
	}
	cmd := req.Command()
	if !strings.Contains(cmd, "neighbor=02:06:07:08:09:0a,0x0000,134,129,15") ||
		strings.Contains(cmd, "disassoc_timer=") || !strings.Contains(cmd, " pref=1") {
		t.Fatalf("unsafe or missing targeted request: %q", cmd)
	}
	if _, ok := PlanTargetedRequest(now, sta, policy, nil); ok {
		t.Fatal("issued request without a candidate")
	}
}
