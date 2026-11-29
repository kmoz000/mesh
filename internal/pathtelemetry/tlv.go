// Package pathtelemetry encodes bounded v3 Report extras for AP identity and
// cached unassociated BSS observations. It is pure wire-data handling: it
// neither scans nor changes an association, route or radio.
package pathtelemetry

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sort"
)

const (
	MaxBytes      = 384 // v3 Report extras budget, after the fixed outcome trailer
	MaxAPBSS      = 4
	MaxCandidates = 4
	MaxSSID       = 32
	MaxAgeMS      = 30_000

	typeAPBSS          = 1
	typeCandidate      = 2
	typeDirectiveState = 4 // type 3 is exercised as an unknown optional extension
	typeTrialReadiness = 5 // noncritical; older v3 decoders skip it
	flagKnown          = 0x80
	knownAKMs          = AKMSAE | AKMPSK | AKMOWE | AKMEAP
)

const (
	AKMSAE uint8 = 1 << iota
	AKMPSK
	AKMOWE
	AKMEAP
)

var (
	ErrInvalid  = errors.New("pathtelemetry: invalid v3 Report extras")
	ErrCapacity = errors.New("pathtelemetry: extras exceed bound")
)

// Security contains explicit readback/advertisement knowledge. Missing AKM
// or PMF remains unknown, even for an SAE SSID; no credential is serialized.
type Security struct {
	AKM      uint8
	AKMKnown bool
	PMF      uint8 // 0=disabled, 1=optional, 2=required
	PMFKnown bool
}

type APBSS struct {
	Radio        uint8
	BSSID        [6]byte
	FrequencyMHz uint16
	SSID         string
	Security     Security
}

// Candidate is a read-only scan-cache observation. AgeMS is the cache age at
// Report generation, not a promise that the BSS is still reachable at receipt.
type Candidate struct {
	Radio        uint8
	BSSID        [6]byte
	FrequencyMHz uint16
	SignalDBm    int8
	AgeMS        uint16
	SSID         string
	Security     Security
}

type Extras struct {
	APBSS          [MaxAPBSS]APBSS
	NumAPBSS       int
	Candidates     [MaxCandidates]Candidate
	NumCandidates  int
	DirectiveState DirectiveState
	TrialReadiness TrialReadiness
}

// TrialReadiness is a short-lived agent-local eligibility statement. It is
// still rechecked before radio mutation and is not forwarding proof.
type TrialReadiness struct {
	Present      bool
	Radio        uint8
	CurrentBSSID [6]byte
	TargetBSSID  [6]byte
	FrequencyMHz uint16
}

// DirectiveState is an agent-boot scoped gate snapshot. Present distinguishes
// an explicit zero watermark from an older agent that supplied no proof.
type DirectiveState struct {
	Present           bool
	HighestAcceptedID uint64
	TrialActive       bool
}

func validMAC(m [6]byte) bool { return m != ([6]byte{}) && m[0]&1 == 0 }
func validFreq(f uint16) bool { return f >= 2400 && f <= 7125 }
func validSSID(s string) bool { return len(s) > 0 && len(s) <= MaxSSID }
func validSecurity(s Security) bool {
	return (!s.AKMKnown && s.AKM == 0 || s.AKMKnown && s.AKM != 0 && s.AKM&^knownAKMs == 0) &&
		(!s.PMFKnown && s.PMF == 0 || s.PMFKnown && s.PMF <= 2)
}

func securityByte(value uint8, known bool) byte {
	if known {
		return value | flagKnown
	}
	return 0
}

func parseSecurity(akm, pmf byte) (Security, bool) {
	if akm&^(flagKnown|knownAKMs) != 0 || pmf&^byte(flagKnown|3) != 0 {
		return Security{}, false
	}
	s := Security{AKM: akm &^ flagKnown, AKMKnown: akm&flagKnown != 0,
		PMF: pmf &^ flagKnown, PMFKnown: pmf&flagKnown != 0}
	return s, validSecurity(s)
}

func lessAP(a, b APBSS) bool {
	if a.Radio != b.Radio {
		return a.Radio < b.Radio
	}
	return bytes.Compare(a.BSSID[:], b.BSSID[:]) < 0
}
func lessCandidate(a, b Candidate) bool {
	if a.Radio != b.Radio {
		return a.Radio < b.Radio
	}
	return bytes.Compare(a.BSSID[:], b.BSSID[:]) < 0
}

// Append encodes AP BSS records first, then candidates, each sorted by radio
// and BSSID so caller iteration order cannot change the authenticated bytes.
// The TLV header is one type byte and a big-endian uint16 value length. The
// caller appends the result after the v3 Report's fixed outcome trailer and
// two-byte extras-length prefix.
func Append(dst []byte, e Extras) ([]byte, error) {
	if e.NumAPBSS < 0 || e.NumAPBSS > MaxAPBSS || e.NumCandidates < 0 || e.NumCandidates > MaxCandidates {
		return dst, ErrCapacity
	}
	var aps [MaxAPBSS]APBSS
	var candidates [MaxCandidates]Candidate
	copy(aps[:], e.APBSS[:e.NumAPBSS])
	copy(candidates[:], e.Candidates[:e.NumCandidates])
	sort.Slice(aps[:e.NumAPBSS], func(i, j int) bool { return lessAP(aps[i], aps[j]) })
	sort.Slice(candidates[:e.NumCandidates], func(i, j int) bool { return lessCandidate(candidates[i], candidates[j]) })
	for i := 0; i < e.NumAPBSS; i++ {
		a := aps[i]
		if !validMAC(a.BSSID) || !validFreq(a.FrequencyMHz) || !validSSID(a.SSID) || !validSecurity(a.Security) {
			return dst, ErrInvalid
		}
		for j := 0; j < i; j++ {
			if a.BSSID == aps[j].BSSID {
				return dst, ErrInvalid
			}
		}
	}
	for i := 0; i < e.NumCandidates; i++ {
		c := candidates[i]
		if !validMAC(c.BSSID) || !validFreq(c.FrequencyMHz) || !validSSID(c.SSID) || !validSecurity(c.Security) ||
			c.SignalDBm >= 0 || c.SignalDBm < -127 || c.AgeMS > MaxAgeMS {
			return dst, ErrInvalid
		}
		for j := 0; j < i; j++ {
			if c.BSSID == candidates[j].BSSID {
				return dst, ErrInvalid
			}
		}
		for j := 0; j < e.NumAPBSS; j++ {
			if c.BSSID == aps[j].BSSID {
				return dst, ErrInvalid // one BSSID cannot be both locally owned and an unassociated candidate
			}
		}
	}
	start := len(dst)
	for i := 0; i < e.NumAPBSS; i++ {
		a := aps[i]
		dst = append(dst, typeAPBSS, 0, byte(12+len(a.SSID)))
		dst = append(dst, a.Radio)
		dst = append(dst, a.BSSID[:]...)
		dst = binary.BigEndian.AppendUint16(dst, a.FrequencyMHz)
		dst = append(dst, securityByte(a.Security.AKM, a.Security.AKMKnown), securityByte(a.Security.PMF, a.Security.PMFKnown), byte(len(a.SSID)))
		dst = append(dst, a.SSID...)
	}
	for i := 0; i < e.NumCandidates; i++ {
		c := candidates[i]
		dst = append(dst, typeCandidate, 0, byte(15+len(c.SSID)))
		dst = append(dst, c.Radio)
		dst = append(dst, c.BSSID[:]...)
		dst = binary.BigEndian.AppendUint16(dst, c.FrequencyMHz)
		dst = append(dst, byte(c.SignalDBm))
		dst = binary.BigEndian.AppendUint16(dst, c.AgeMS)
		dst = append(dst, securityByte(c.Security.AKM, c.Security.AKMKnown), securityByte(c.Security.PMF, c.Security.PMFKnown), byte(len(c.SSID)))
		dst = append(dst, c.SSID...)
	}
	if e.DirectiveState.Present {
		dst = append(dst, typeDirectiveState, 0, 9)
		dst = binary.BigEndian.AppendUint64(dst, e.DirectiveState.HighestAcceptedID)
		if e.DirectiveState.TrialActive {
			dst = append(dst, 1)
		} else {
			dst = append(dst, 0)
		}
	} else if e.DirectiveState != (DirectiveState{}) {
		return dst[:start], ErrInvalid
	}
	if r := e.TrialReadiness; r.Present {
		if !validMAC(r.CurrentBSSID) || !validMAC(r.TargetBSSID) ||
			r.CurrentBSSID == r.TargetBSSID || !validFreq(r.FrequencyMHz) {
			return dst[:start], ErrInvalid
		}
		dst = append(dst, typeTrialReadiness, 0, 15, r.Radio)
		dst = append(dst, r.CurrentBSSID[:]...)
		dst = append(dst, r.TargetBSSID[:]...)
		dst = binary.BigEndian.AppendUint16(dst, r.FrequencyMHz)
	} else if r != (TrialReadiness{}) {
		return dst[:start], ErrInvalid
	}
	if len(dst)-start > MaxBytes {
		return dst[:start], ErrCapacity
	}
	return dst, nil
}

// Parse rejects malformed known records and unknown critical (high-bit) TLVs.
// Unknown noncritical TLVs are skipped for forward compatibility. On error,
// out is unchanged. A parsed candidate is never an actuation authorization.
func Parse(raw []byte, out *Extras) error {
	if out == nil {
		return ErrInvalid
	}
	if len(raw) > MaxBytes {
		return ErrCapacity
	}
	var result Extras
	for len(raw) > 0 {
		if len(raw) < 3 {
			return ErrInvalid
		}
		typ := raw[0]
		n := int(binary.BigEndian.Uint16(raw[1:3]))
		raw = raw[3:]
		if n > len(raw) {
			return ErrInvalid
		}
		value := raw[:n]
		raw = raw[n:]
		switch typ {
		case typeTrialReadiness:
			if result.TrialReadiness.Present || len(value) != 15 {
				return ErrInvalid
			}
			r := TrialReadiness{Present: true, Radio: value[0], FrequencyMHz: binary.BigEndian.Uint16(value[13:15])}
			copy(r.CurrentBSSID[:], value[1:7])
			copy(r.TargetBSSID[:], value[7:13])
			if !validMAC(r.CurrentBSSID) || !validMAC(r.TargetBSSID) ||
				r.CurrentBSSID == r.TargetBSSID || !validFreq(r.FrequencyMHz) {
				return ErrInvalid
			}
			result.TrialReadiness = r
		case typeDirectiveState:
			if result.DirectiveState.Present || len(value) != 9 || value[8] > 1 {
				return ErrInvalid
			}
			result.DirectiveState = DirectiveState{Present: true, HighestAcceptedID: binary.BigEndian.Uint64(value[:8]), TrialActive: value[8] == 1}
		case typeAPBSS:
			if result.NumAPBSS >= MaxAPBSS || len(value) < 12 || len(value) != 12+int(value[11]) {
				return ErrInvalid
			}
			a := APBSS{Radio: value[0], FrequencyMHz: binary.BigEndian.Uint16(value[7:9]), SSID: string(value[12:])}
			copy(a.BSSID[:], value[1:7])
			var ok bool
			a.Security, ok = parseSecurity(value[9], value[10])
			if !ok || !validMAC(a.BSSID) || !validFreq(a.FrequencyMHz) || !validSSID(a.SSID) {
				return ErrInvalid
			}
			for i := 0; i < result.NumAPBSS; i++ {
				if result.APBSS[i].BSSID == a.BSSID {
					return ErrInvalid
				}
			}
			for i := 0; i < result.NumCandidates; i++ {
				if result.Candidates[i].BSSID == a.BSSID {
					return ErrInvalid
				}
			}
			result.APBSS[result.NumAPBSS] = a
			result.NumAPBSS++
		case typeCandidate:
			if result.NumCandidates >= MaxCandidates || len(value) < 15 || len(value) != 15+int(value[14]) {
				return ErrInvalid
			}
			c := Candidate{Radio: value[0], FrequencyMHz: binary.BigEndian.Uint16(value[7:9]), SignalDBm: int8(value[9]), AgeMS: binary.BigEndian.Uint16(value[10:12]), SSID: string(value[15:])}
			copy(c.BSSID[:], value[1:7])
			var ok bool
			c.Security, ok = parseSecurity(value[12], value[13])
			if !ok || !validMAC(c.BSSID) || !validFreq(c.FrequencyMHz) || !validSSID(c.SSID) || c.SignalDBm >= 0 || c.SignalDBm < -127 || c.AgeMS > MaxAgeMS {
				return ErrInvalid
			}
			for i := 0; i < result.NumCandidates; i++ {
				if result.Candidates[i].BSSID == c.BSSID {
					return ErrInvalid
				}
			}
			for i := 0; i < result.NumAPBSS; i++ {
				if result.APBSS[i].BSSID == c.BSSID {
					return ErrInvalid
				}
			}
			result.Candidates[result.NumCandidates] = c
			result.NumCandidates++
		default:
			if typ&0x80 != 0 {
				return ErrInvalid
			}
		}
	}
	*out = result
	return nil
}
