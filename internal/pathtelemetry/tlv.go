// Package pathtelemetry encodes bounded v3 Report extras for AP identity and
// cached unassociated BSS observations. It is pure wire-data handling: it
// neither scans nor changes an association, route or radio.
package pathtelemetry

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/netip"
	"regexp"
	"sort"
	"time"
)

const (
	MaxBytes          = 384 // v3 Report extras budget, after the fixed outcome trailer
	MaxAPBSS          = 4
	MaxCandidates     = 4
	MaxParentStations = 8
	MaxSSID           = 32
	MaxAgeMS          = 30_000

	typeAPBSS          = 1
	typeCandidate      = 2
	typeDirectiveState = 4  // type 3 is exercised as an unknown optional extension
	typeTrialReadiness = 5  // noncritical; older v3 decoders skip it
	typeParentStation  = 7  // type 6 is exercised as an unknown optional extension
	typeParentProof    = 8  // challenged fresh AP station readback; never cached visibility
	typeClientRoute    = 9  // opt-in routed client prefix readback, not actuation proof
	typeRouteOutcome   = 10 // acknowledgment of route prepare/commit/withdraw
	typeSlowService    = 12 // optional current-BSSID service evidence
	typeServiceMeasure = 11 // optional exact-target measurement gate; older v3 decoders skip it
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
	ServicePath       ServicePath
	APBSS             [MaxAPBSS]APBSS
	NumAPBSS          int
	Candidates        [MaxCandidates]Candidate
	NumCandidates     int
	DirectiveState    DirectiveState
	TrialReadiness    TrialReadiness
	ParentStations    [MaxParentStations]ParentStation
	NumParentStations int
	ParentProof       ParentProof
	ClientRoute       ClientRoute
	RouteOutcome      RouteOutcome
}

type RouteOutcomeStatus uint8

const (
	RoutePrepared  RouteOutcomeStatus = 1
	RouteCommitted RouteOutcomeStatus = 2
	RouteWithdrawn RouteOutcomeStatus = 3
	RouteRejected  RouteOutcomeStatus = 4
)

// RouteOutcome is an authenticated statement by the agent, never independent
// proof that the kernel route/firewall or a physical client path works.
type RouteOutcome struct {
	Present         bool
	ID              uint64
	Phase           uint8
	Status          RouteOutcomeStatus
	PlanHash        [16]byte
	DHCPGeneration  uint64
	LeaseGeneration uint64
}

func validRouteOutcome(o RouteOutcome) bool {
	return o.Present && o.ID != 0 && o.Phase >= 1 && o.Phase <= 3 &&
		o.Status >= RoutePrepared && o.Status <= RouteRejected &&
		o.PlanHash != ([16]byte{}) && o.DHCPGeneration != 0 && o.LeaseGeneration != 0 &&
		(o.Status == RouteRejected || uint8(o.Status) == o.Phase)
}

// ClientRoute is an authenticated report of local readbacks. Its flags are
// assertions by the reporting agent; the controller must independently check
// DHCP ownership, parent identity and the root return-path policy.
type ClientRoute struct {
	Present         bool
	Prefix          netip.Prefix
	Gateway         netip.Addr
	BackhaulIP      netip.Addr
	ClientIf        string
	BackhaulIf      string
	ParentBSSID     [6]byte
	DHCPGeneration  uint64
	LeaseGeneration uint64
	AgeMS           uint16
	Flags           uint8
}

const (
	ClientGatewayPresent uint8 = 1 << iota
	ClientDHCPExclusive
	ClientNoDuplicateLease
	ClientBackhaulAssociated
	ClientThreeAddress
	ClientFirewallPolicyAllowed
)

const RequiredClientRouteFlags = ClientGatewayPresent | ClientDHCPExclusive |
	ClientNoDuplicateLease | ClientBackhaulAssociated | ClientThreeAddress |
	ClientFirewallPolicyAllowed

var clientIfName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

func validClientRoute(r ClientRoute) bool {
	return r.Present && r.Prefix.IsValid() && r.Prefix.Addr().Is4() &&
		r.Prefix == r.Prefix.Masked() && r.Prefix.Bits() >= 1 && r.Prefix.Bits() <= 30 &&
		r.Gateway.Is4() && r.Prefix.Contains(r.Gateway) &&
		r.Gateway != r.Prefix.Addr() && r.Gateway != lastIPv4(r.Prefix) &&
		r.BackhaulIP.Is4() && !r.Prefix.Contains(r.BackhaulIP) &&
		clientIfName.MatchString(r.ClientIf) && clientIfName.MatchString(r.BackhaulIf) &&
		r.ClientIf != r.BackhaulIf && validMAC(r.ParentBSSID) &&
		r.DHCPGeneration != 0 && r.LeaseGeneration != 0 && r.AgeMS <= 3000 &&
		r.Flags == RequiredClientRouteFlags
}

func lastIPv4(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	u := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	u |= uint32(0xffffffff) >> p.Bits()
	return netip.AddrFrom4([4]byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)})
}

// ClientRouteDigest binds a route transaction to one exact authenticated
// client-prefix report, including DHCP/lease generations and parent identity.
func ClientRouteDigest(r ClientRoute) ([16]byte, error) {
	var out [16]byte
	// Age dates a readback and changes on every Report; it is checked by
	// freshness gates but is not part of the stable transaction identity.
	r.AgeMS = 0
	raw, err := Append(nil, Extras{ClientRoute: r})
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(raw)
	copy(out[:], sum[:16])
	return out, nil
}

// ParentProof binds a fresh parent-side read to a controller Query exchange.
// A producer must perform the AP/STA read after accepting that Query; this
// structure alone does not establish that causal ordering.
type ParentProof struct {
	Present    bool
	Challenge  [16]byte
	BSSID      [6]byte
	StationMAC [6]byte
	AgeMS      uint16
}

// ParentStation is a parent-side hostapd observation. The authenticated
// report binds it to its sender; only a controller-owned NodeID-to-STA-MAC
// binding can identify the child. It does not prove packet forwarding.
type ParentStation struct {
	BSSID      [6]byte
	StationMAC [6]byte
	AgeMS      uint16
}

// TrialReadiness is a short-lived agent-local eligibility statement. It is
// still rechecked before radio mutation and is not forwarding proof.
type TrialReadiness struct {
	Present      bool
	Radio        uint8
	CurrentBSSID [6]byte
	TargetBSSID  [6]byte
	FrequencyMHz uint16
	// ServiceMeasureReady means the agent installed an exact source-bound
	// baseline/target measurement gate before advertising this trial.
	ServiceMeasureReady bool
	SlowService         SlowServiceEvidence
}

// SlowServiceEvidence summarizes consecutive successful connects over the
// operator's latency budget on this exact current parent. The age refers to
// the oldest observation and advances while a readiness report is cached.
type SlowServiceEvidence struct {
	Samples      uint8
	BudgetMS     uint16
	MinConnectMS uint16
	OldestAgeMS  uint16
}

func (s SlowServiceEvidence) Valid() bool {
	return s.Samples >= 3 && s.BudgetMS > 0 && s.MinConnectMS > s.BudgetMS &&
		s.OldestAgeMS <= 10000 && int(s.OldestAgeMS) >= (int(s.Samples)-1)*1000
}

// Aged advances the oldest observation to the report or decision time.
func (s SlowServiceEvidence) Aged(elapsed time.Duration) SlowServiceEvidence {
	if !s.Valid() || elapsed < 0 || elapsed > time.Duration(10000-s.OldestAgeMS)*time.Millisecond {
		return SlowServiceEvidence{}
	}
	s.OldestAgeMS += uint16((elapsed + time.Millisecond - 1) / time.Millisecond)
	return s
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
	if e.NumAPBSS < 0 || e.NumAPBSS > MaxAPBSS || e.NumCandidates < 0 || e.NumCandidates > MaxCandidates ||
		e.NumParentStations < 0 || e.NumParentStations > MaxParentStations {
		return dst, ErrCapacity
	}
	var aps [MaxAPBSS]APBSS
	var candidates [MaxCandidates]Candidate
	copy(aps[:], e.APBSS[:e.NumAPBSS])
	copy(candidates[:], e.Candidates[:e.NumCandidates])
	var parentStations [MaxParentStations]ParentStation
	copy(parentStations[:], e.ParentStations[:e.NumParentStations])
	sort.Slice(aps[:e.NumAPBSS], func(i, j int) bool { return lessAP(aps[i], aps[j]) })
	sort.Slice(candidates[:e.NumCandidates], func(i, j int) bool { return lessCandidate(candidates[i], candidates[j]) })
	sort.Slice(parentStations[:e.NumParentStations], func(i, j int) bool {
		if cmp := bytes.Compare(parentStations[i].BSSID[:], parentStations[j].BSSID[:]); cmp != 0 {
			return cmp < 0
		}
		return bytes.Compare(parentStations[i].StationMAC[:], parentStations[j].StationMAC[:]) < 0
	})
	for i := 0; i < e.NumParentStations; i++ {
		p := parentStations[i]
		if !validMAC(p.BSSID) || !validMAC(p.StationMAC) || p.BSSID == p.StationMAC || p.AgeMS > MaxAgeMS ||
			(i > 0 && p.BSSID == parentStations[i-1].BSSID && p.StationMAC == parentStations[i-1].StationMAC) {
			return dst, ErrInvalid
		}
		owned := false
		for j := 0; j < e.NumAPBSS; j++ {
			owned = owned || p.BSSID == e.APBSS[j].BSSID
		}
		if !owned {
			return dst, ErrInvalid
		}
	}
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
	for i := 0; i < e.NumParentStations; i++ {
		p := parentStations[i]
		dst = append(dst, typeParentStation, 0, 14)
		dst = append(dst, p.BSSID[:]...)
		dst = append(dst, p.StationMAC[:]...)
		dst = binary.BigEndian.AppendUint16(dst, p.AgeMS)
	}
	if p := e.ParentProof; p.Present {
		if p.Challenge == ([16]byte{}) || !validMAC(p.BSSID) ||
			!validMAC(p.StationMAC) || p.BSSID == p.StationMAC || p.AgeMS > 3000 {
			return dst[:start], ErrInvalid
		}
		owned := false
		for i := 0; i < e.NumAPBSS; i++ {
			owned = owned || p.BSSID == e.APBSS[i].BSSID
		}
		if !owned {
			return dst[:start], ErrInvalid
		}
		dst = append(dst, typeParentProof, 0, 30)
		dst = append(dst, p.Challenge[:]...)
		dst = append(dst, p.BSSID[:]...)
		dst = append(dst, p.StationMAC[:]...)
		dst = binary.BigEndian.AppendUint16(dst, p.AgeMS)
	} else if p != (ParentProof{}) {
		return dst[:start], ErrInvalid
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
		if r.ServiceMeasureReady {
			dst = append(dst, typeServiceMeasure, 0, 6)
			dst = append(dst, r.TargetBSSID[:]...)
		}
		if v := r.SlowService; v != (SlowServiceEvidence{}) {
			if !r.ServiceMeasureReady || !v.Valid() {
				return dst[:start], ErrInvalid
			}
			dst = append(dst, typeSlowService, 0, 13)
			dst = append(dst, r.CurrentBSSID[:]...)
			dst = append(dst, v.Samples)
			dst = binary.BigEndian.AppendUint16(dst, v.BudgetMS)
			dst = binary.BigEndian.AppendUint16(dst, v.MinConnectMS)
			dst = binary.BigEndian.AppendUint16(dst, v.OldestAgeMS)
		}
	} else if r != (TrialReadiness{}) {
		return dst[:start], ErrInvalid
	}
	if r := e.ClientRoute; r.Present {
		if !validClientRoute(r) {
			return dst[:start], ErrInvalid
		}
		valueLen := 4 + 1 + 4 + 4 + 1 + len(r.ClientIf) + 1 + len(r.BackhaulIf) + 6 + 8 + 8 + 2 + 1
		dst = append(dst, typeClientRoute, byte(valueLen>>8), byte(valueLen))
		p, g, b := r.Prefix.Addr().As4(), r.Gateway.As4(), r.BackhaulIP.As4()
		dst = append(dst, p[:]...)
		dst = append(dst, byte(r.Prefix.Bits()))
		dst = append(dst, g[:]...)
		dst = append(dst, b[:]...)
		dst = append(dst, byte(len(r.ClientIf)))
		dst = append(dst, r.ClientIf...)
		dst = append(dst, byte(len(r.BackhaulIf)))
		dst = append(dst, r.BackhaulIf...)
		dst = append(dst, r.ParentBSSID[:]...)
		dst = binary.BigEndian.AppendUint64(dst, r.DHCPGeneration)
		dst = binary.BigEndian.AppendUint64(dst, r.LeaseGeneration)
		dst = binary.BigEndian.AppendUint16(dst, r.AgeMS)
		dst = append(dst, r.Flags)
	} else if r != (ClientRoute{}) {
		return dst[:start], ErrInvalid
	}
	if o := e.RouteOutcome; o.Present {
		if !validRouteOutcome(o) {
			return dst[:start], ErrInvalid
		}
		dst = append(dst, typeRouteOutcome, 0, 42)
		dst = binary.BigEndian.AppendUint64(dst, o.ID)
		dst = append(dst, o.Phase, byte(o.Status))
		dst = append(dst, o.PlanHash[:]...)
		dst = binary.BigEndian.AppendUint64(dst, o.DHCPGeneration)
		dst = binary.BigEndian.AppendUint64(dst, o.LeaseGeneration)
	} else if o != (RouteOutcome{}) {
		return dst[:start], ErrInvalid
	}
	if p := e.ServicePath; p != (ServicePath{}) {
		if !p.Valid() {
			return dst[:start], ErrInvalid
		}
		dst = p.appendTo(dst)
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
	var serviceBSSID [6]byte
	serviceSeen := false
	var slow SlowServiceEvidence
	var slowBSSID [6]byte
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
		case typeServicePath:
			p, ok := parseServicePath(value)
			if !ok || result.ServicePath != (ServicePath{}) {
				return ErrInvalid
			}
			result.ServicePath = p
		case typeRouteOutcome:
			if result.RouteOutcome.Present || len(value) != 42 {
				return ErrInvalid
			}
			o := RouteOutcome{Present: true, ID: binary.BigEndian.Uint64(value[:8]),
				Phase: value[8], Status: RouteOutcomeStatus(value[9]),
				DHCPGeneration:  binary.BigEndian.Uint64(value[26:34]),
				LeaseGeneration: binary.BigEndian.Uint64(value[34:42])}
			copy(o.PlanHash[:], value[10:26])
			if !validRouteOutcome(o) {
				return ErrInvalid
			}
			result.RouteOutcome = o
		case typeClientRoute:
			if result.ClientRoute.Present || len(value) < 41 {
				return ErrInvalid
			}
			r := ClientRoute{Present: true}
			r.Prefix = netip.PrefixFrom(netip.AddrFrom4([4]byte(value[:4])), int(value[4]))
			r.Gateway = netip.AddrFrom4([4]byte(value[5:9]))
			r.BackhaulIP = netip.AddrFrom4([4]byte(value[9:13]))
			nClient := int(value[13])
			if nClient < 1 || nClient > 15 || len(value) < 14+nClient+1 {
				return ErrInvalid
			}
			r.ClientIf = string(value[14 : 14+nClient])
			off := 14 + nClient
			nBH := int(value[off])
			off++
			if nBH < 1 || nBH > 15 || len(value) != off+nBH+6+8+8+2+1 {
				return ErrInvalid
			}
			r.BackhaulIf = string(value[off : off+nBH])
			off += nBH
			copy(r.ParentBSSID[:], value[off:off+6])
			off += 6
			r.DHCPGeneration = binary.BigEndian.Uint64(value[off : off+8])
			off += 8
			r.LeaseGeneration = binary.BigEndian.Uint64(value[off : off+8])
			off += 8
			r.AgeMS = binary.BigEndian.Uint16(value[off : off+2])
			off += 2
			r.Flags = value[off]
			if !validClientRoute(r) {
				return ErrInvalid
			}
			result.ClientRoute = r
		case typeParentProof:
			if result.ParentProof.Present || len(value) != 30 {
				return ErrInvalid
			}
			p := ParentProof{Present: true, AgeMS: binary.BigEndian.Uint16(value[28:30])}
			copy(p.Challenge[:], value[:16])
			copy(p.BSSID[:], value[16:22])
			copy(p.StationMAC[:], value[22:28])
			if p.Challenge == ([16]byte{}) || !validMAC(p.BSSID) ||
				!validMAC(p.StationMAC) || p.BSSID == p.StationMAC || p.AgeMS > 3000 {
				return ErrInvalid
			}
			result.ParentProof = p
		case typeParentStation:
			if result.NumParentStations >= MaxParentStations || len(value) != 14 {
				return ErrInvalid
			}
			var p ParentStation
			copy(p.BSSID[:], value[:6])
			copy(p.StationMAC[:], value[6:12])
			p.AgeMS = binary.BigEndian.Uint16(value[12:14])
			if !validMAC(p.BSSID) || !validMAC(p.StationMAC) || p.BSSID == p.StationMAC || p.AgeMS > MaxAgeMS {
				return ErrInvalid
			}
			for i := 0; i < result.NumParentStations; i++ {
				if result.ParentStations[i].BSSID == p.BSSID && result.ParentStations[i].StationMAC == p.StationMAC {
					return ErrInvalid
				}
			}
			result.ParentStations[result.NumParentStations] = p
			result.NumParentStations++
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
		case typeSlowService:
			if slow.Samples != 0 || len(value) != 13 {
				return ErrInvalid
			}
			copy(slowBSSID[:], value[:6])
			slow = SlowServiceEvidence{Samples: value[6], BudgetMS: binary.BigEndian.Uint16(value[7:9]), MinConnectMS: binary.BigEndian.Uint16(value[9:11]), OldestAgeMS: binary.BigEndian.Uint16(value[11:13])}
			if !slow.Valid() || !validMAC(slowBSSID) {
				return ErrInvalid
			}
		case typeServiceMeasure:
			if serviceSeen || len(value) != 6 {
				return ErrInvalid
			}
			copy(serviceBSSID[:], value)
			if !validMAC(serviceBSSID) {
				return ErrInvalid
			}
			serviceSeen = true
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
	if serviceSeen {
		if !result.TrialReadiness.Present || result.TrialReadiness.TargetBSSID != serviceBSSID {
			return ErrInvalid
		}
		result.TrialReadiness.ServiceMeasureReady = true
	}
	if slow.Samples != 0 {
		if !serviceSeen || slowBSSID != result.TrialReadiness.CurrentBSSID {
			return ErrInvalid
		}
		result.TrialReadiness.SlowService = slow
	}
	for i := 0; i < result.NumParentStations; i++ {
		owned := false
		for j := 0; j < result.NumAPBSS; j++ {
			owned = owned || result.ParentStations[i].BSSID == result.APBSS[j].BSSID
		}
		if !owned {
			return ErrInvalid
		}
	}
	if result.ParentProof.Present {
		owned := false
		for i := 0; i < result.NumAPBSS; i++ {
			owned = owned || result.ParentProof.BSSID == result.APBSS[i].BSSID
		}
		if !owned {
			return ErrInvalid
		}
	}
	*out = result
	return nil
}
