package pathtelemetry

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/hostapd"
)

func mac(last byte) [6]byte { return [6]byte{2, 3, 0x7f, 0x12, 0xdd, last} }

func TestV3TelemetryRoundTripDeterministicAndUnknownPMF(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	ap, ok := APFromReadback(hostapd.APIdentity{BSSID: mac(0xdf), SSID: "wmesh-bh", AKM: "SAE", FrequencyMHz: 6595, ObservedAt: now}, 2, now, time.Second)
	if !ok || ap.Security.PMFKnown {
		t.Fatalf("AP readback incorrectly inferred PMF: %+v", ap)
	}
	c1, ok := CandidateFromCache(backhaul.Candidate{BSSID: mac(0xa1), SSID: "wmesh-bh", FrequencyMHz: 6595, SignalDBm: -51,
		AKMAdvertised: "SAE", ObservedAt: now.Add(-2 * time.Second)}, 2, now)
	if !ok {
		t.Fatal("fresh candidate rejected")
	}
	c2 := c1
	c2.BSSID = mac(0xa0)
	c2.AgeMS = 3000
	e := Extras{NumAPBSS: 1, NumCandidates: 2}
	e.APBSS[0] = ap
	e.Candidates[0], e.Candidates[1] = c1, c2
	a, err := Append(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	e.Candidates[0], e.Candidates[1] = c2, c1
	b, err := Append(nil, e)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("report order changed TLV bytes: %x != %x err=%v", a, b, err)
	}
	var got Extras
	if err := Parse(a, &got); err != nil {
		t.Fatal(err)
	}
	if got.NumAPBSS != 1 || got.NumCandidates != 2 || got.APBSS[0].Security.PMFKnown ||
		got.Candidates[0].BSSID != mac(0xa0) || got.Candidates[1].BSSID != mac(0xa1) ||
		got.Candidates[1].AgeMS != 2000 {
		t.Fatalf("parsed extras=%+v", got)
	}
}

func TestV3TelemetryRejectsCorruptionAndIsAtomic(t *testing.T) {
	e := Extras{NumAPBSS: 1}
	e.APBSS[0] = APBSS{Radio: 2, BSSID: mac(1), SSID: "wmesh-bh", FrequencyMHz: 6595,
		Security: Security{AKM: AKMSAE, AKMKnown: true, PMF: 2, PMFKnown: true}}
	raw, err := Append(nil, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{
		raw[:len(raw)-1],
		append([]byte(nil), 0x81, 0, 0),
		append(append([]byte(nil), raw...), 0, 0, 1),
	} {
		old := Extras{NumCandidates: 1}
		old.Candidates[0].BSSID = mac(7)
		got := old
		if err := Parse(bad, &got); err == nil || !reflect.DeepEqual(got, old) {
			t.Fatalf("accepted corrupted extras or mutated output: %x %+v %v", bad, got, err)
		}
	}
	tooLong := bytes.Repeat([]byte{0}, MaxBytes+1)
	if err := Parse(tooLong, &e); err != ErrCapacity {
		t.Fatalf("oversize parse=%v", err)
	}
	bad := Extras{NumCandidates: 1}
	bad.Candidates[0] = Candidate{Radio: 2, BSSID: mac(2), SSID: "wmesh-bh", FrequencyMHz: 6595, SignalDBm: -50, AgeMS: MaxAgeMS + 1}
	if _, err := Append(nil, bad); err != ErrInvalid {
		t.Fatalf("stale candidate encoded: %v", err)
	}
}

func TestReadbackFreshnessAndAKMCompleteness(t *testing.T) {
	now := time.Now()
	a := hostapd.APIdentity{BSSID: mac(1), SSID: "wmesh-bh", AKM: "SAE UNKNOWN", FrequencyMHz: 6595, ObservedAt: now.Add(-2 * time.Second)}
	if _, ok := APFromReadback(a, 2, now, time.Second); ok {
		t.Fatal("stale AP accepted")
	}
	a.ObservedAt = now
	ap, ok := APFromReadback(a, 2, now, time.Second)
	if !ok || ap.Security.AKMKnown {
		t.Fatalf("unknown AKM should remain unknown: %+v", ap)
	}
	c := backhaul.Candidate{BSSID: mac(2), SSID: "wmesh-bh", FrequencyMHz: 6595, SignalDBm: -50, ObservedAt: now.Add(-31 * time.Second)}
	if _, ok := CandidateFromCache(c, 2, now); ok {
		t.Fatal("stale cache candidate accepted")
	}
	c.ObservedAt = now.Add(-time.Second)
	c.SignalDBm = 200
	if _, ok := CandidateFromCache(c, 2, now); ok {
		t.Fatal("overflow signal accepted")
	}
}

func TestV3TelemetryCapacityAndOptionalUnknownTLV(t *testing.T) {
	var e Extras
	e.NumAPBSS, e.NumCandidates = MaxAPBSS, MaxCandidates
	for i := 0; i < MaxAPBSS; i++ {
		e.APBSS[i] = APBSS{Radio: uint8(i), BSSID: mac(byte(i + 1)),
			FrequencyMHz: 6595, SSID: "12345678901234567890123456789012"}
	}
	for i := 0; i < MaxCandidates; i++ {
		e.Candidates[i] = Candidate{Radio: uint8(i), BSSID: mac(byte(i + 11)),
			FrequencyMHz: 6595, SignalDBm: -50, AgeMS: 1000,
			SSID: "12345678901234567890123456789012"}
	}
	prefix := []byte{0xaa, 0xbb}
	got, err := Append(append([]byte(nil), prefix...), e)
	if err != ErrCapacity || !bytes.Equal(got, prefix) {
		t.Fatalf("oversize extras changed caller prefix: %x, %v", got, err)
	}
	var out Extras
	if err := Parse([]byte{3, 0, 2, 0xbe, 0xef}, &out); err != nil || out.NumAPBSS != 0 || out.NumCandidates != 0 {
		t.Fatalf("noncritical future TLV not skipped: %+v %v", out, err)
	}
}

func TestV3TelemetryRejectsOwnedCandidateCollision(t *testing.T) {
	e := Extras{NumAPBSS: 1, NumCandidates: 1}
	e.APBSS[0] = APBSS{Radio: 1, BSSID: mac(4), FrequencyMHz: 6595, SSID: "wmesh-bh"}
	e.Candidates[0] = Candidate{Radio: 2, BSSID: mac(4), FrequencyMHz: 6595,
		SignalDBm: -45, AgeMS: 1000, SSID: "wmesh-bh"}
	if _, err := Append(nil, e); err != ErrInvalid {
		t.Fatalf("owned/candidate BSSID collision encoded: %v", err)
	}
	owned, err := Append(nil, Extras{NumAPBSS: 1, APBSS: e.APBSS})
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := Append(nil, Extras{NumCandidates: 1, Candidates: e.Candidates})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{append(append([]byte(nil), owned...), candidate...), append(append([]byte(nil), candidate...), owned...)} {
		if err := Parse(raw, &Extras{}); err != ErrInvalid {
			t.Fatalf("owned/candidate collision parsed: %v", err)
		}
	}
}
