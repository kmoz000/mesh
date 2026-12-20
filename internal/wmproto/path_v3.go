package wmproto

import (
	"encoding/binary"
	"net/netip"
)

const (
	// V3 keeps the v2 Ack prefix and appends one fixed-size optional directive.
	AckBodySizeV3           = AckBodySize + 1 + 8 + 16 + 6 + 1 + 2 + 2
	AckRouteExtensionSizeV3 = 1 + 8 + 1 + 4 + 1 + 4 + 8 + 8 + 16 + 2
	AckBodySizeV3Route      = AckBodySizeV3 + AckRouteExtensionSizeV3
	// V3 keeps the v2 Report records and appends one fixed-size outcome.
	ReportOutcomeSizeV3   = 1 + 8 + 1 + 6
	ReportExtrasLenSizeV3 = 2
	MaxReportExtras       = 384
	MaxPathTrialSeconds   = 120
)

// PathDirective is an authenticated instruction proposal, not proof that a
// target is safe. The agent must validate identity, security and forwarding
// before it changes its own backhaul STA. ID is monotonic within a controller
// boot and agent boot; the surrounding Ack binds the Report exchange.
type PathDirective struct {
	ID           uint64
	TargetNode   NodeID
	TargetBSSID  [6]byte
	Radio        uint8
	FrequencyMHz uint16
	TrialSeconds uint16
}

type AckBodyV3 struct {
	AckBody
	HasDirective      bool
	Directive         PathDirective
	HasRouteDirective bool
	RouteDirective    RouteDirective
}

type RoutePhase uint8

const (
	RoutePrepare  RoutePhase = 1
	RouteCommit   RoutePhase = 2
	RouteWithdraw RoutePhase = 3
)

// RouteDirective is an optional authenticated v3 Ack extension. The agent
// accepts it only after advertising route capability in its own Report. It
// never authorizes a kernel mutation without independent local readbacks.
type RouteDirective struct {
	ID              uint64
	Phase           RoutePhase
	ClientPrefix    netip.Prefix
	ClientGateway   netip.Addr
	DHCPGeneration  uint64
	LeaseGeneration uint64
	PlanHash        [16]byte
	TrialSeconds    uint16
}

func validRouteDirective(d RouteDirective) bool {
	return d.ID != 0 && d.Phase >= RoutePrepare && d.Phase <= RouteWithdraw &&
		d.ClientPrefix.IsValid() && d.ClientPrefix.Addr().Is4() &&
		d.ClientPrefix == d.ClientPrefix.Masked() && d.ClientPrefix.Bits() >= 1 &&
		d.ClientPrefix.Bits() <= 30 && d.ClientGateway.Is4() &&
		d.ClientPrefix.Contains(d.ClientGateway) && d.ClientGateway != d.ClientPrefix.Addr() &&
		d.ClientGateway != routeLastIPv4(d.ClientPrefix) &&
		d.DHCPGeneration != 0 && d.LeaseGeneration != 0 && d.PlanHash != ([16]byte{}) &&
		d.TrialSeconds >= 1 && d.TrialSeconds <= 30
}

func routeLastIPv4(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	u := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	u |= uint32(0xffffffff) >> p.Bits()
	return netip.AddrFrom4([4]byte{byte(u >> 24), byte(u >> 16), byte(u >> 8), byte(u)})
}

func validPathDirective(d PathDirective) bool {
	return d.ID != 0 && d.TargetNode != (NodeID{}) &&
		d.TargetBSSID != ([6]byte{}) && d.TargetBSSID[0]&1 == 0 &&
		d.FrequencyMHz >= 2400 && d.FrequencyMHz <= 7125 &&
		d.TrialSeconds > 0 && d.TrialSeconds <= MaxPathTrialSeconds
}

// AppendAckV3 encodes a v3 Ack. Absent directive fields must be zero so a
// receiver cannot interpret unactioned bytes as a latent command.
func AppendAckV3(dst []byte, a *AckBodyV3) ([]byte, error) {
	if a == nil || a.AgentBoot == (BootID{}) || a.ReportSeq == 0 {
		return dst, ErrBody
	}
	if a.HasDirective {
		if !validPathDirective(a.Directive) {
			return dst, ErrBody
		}
	} else if a.Directive != (PathDirective{}) {
		return dst, ErrBody
	}
	if a.HasRouteDirective {
		if !validRouteDirective(a.RouteDirective) || a.HasDirective {
			return dst, ErrBody // never combine unrelated path and route actuation
		}
	} else if a.RouteDirective != (RouteDirective{}) {
		return dst, ErrBody
	}
	dst = AppendAck(dst, &a.AckBody)
	if a.HasDirective {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	dst = binary.BigEndian.AppendUint64(dst, a.Directive.ID)
	dst = append(dst, a.Directive.TargetNode[:]...)
	dst = append(dst, a.Directive.TargetBSSID[:]...)
	dst = append(dst, a.Directive.Radio)
	dst = binary.BigEndian.AppendUint16(dst, a.Directive.FrequencyMHz)
	dst = binary.BigEndian.AppendUint16(dst, a.Directive.TrialSeconds)
	if a.HasRouteDirective {
		d := a.RouteDirective
		dst = append(dst, 1)
		dst = binary.BigEndian.AppendUint64(dst, d.ID)
		dst = append(dst, byte(d.Phase))
		p, g := d.ClientPrefix.Addr().As4(), d.ClientGateway.As4()
		dst = append(dst, p[:]...)
		dst = append(dst, byte(d.ClientPrefix.Bits()))
		dst = append(dst, g[:]...)
		dst = binary.BigEndian.AppendUint64(dst, d.DHCPGeneration)
		dst = binary.BigEndian.AppendUint64(dst, d.LeaseGeneration)
		dst = append(dst, d.PlanHash[:]...)
		dst = binary.BigEndian.AppendUint16(dst, d.TrialSeconds)
	}
	return dst, nil
}

func ParseAckV3(body []byte, out *AckBodyV3) error {
	if out == nil || (len(body) != AckBodySizeV3 && len(body) != AckBodySizeV3Route) {
		return ErrBody
	}
	var a AckBodyV3
	if err := ParseAck(body[:AckBodySize], &a.AckBody); err != nil {
		return err
	}
	if body[AckBodySize] > 1 {
		return ErrBody
	}
	a.HasDirective = body[AckBodySize] == 1
	p := body[AckBodySize+1:]
	a.Directive.ID = binary.BigEndian.Uint64(p[0:8])
	copy(a.Directive.TargetNode[:], p[8:24])
	copy(a.Directive.TargetBSSID[:], p[24:30])
	a.Directive.Radio = p[30]
	a.Directive.FrequencyMHz = binary.BigEndian.Uint16(p[31:33])
	a.Directive.TrialSeconds = binary.BigEndian.Uint16(p[33:35])
	if len(body) == AckBodySizeV3Route {
		r := body[AckBodySizeV3:]
		if r[0] != 1 {
			return ErrBody
		}
		a.HasRouteDirective = true
		d := &a.RouteDirective
		d.ID = binary.BigEndian.Uint64(r[1:9])
		d.Phase = RoutePhase(r[9])
		d.ClientPrefix = netip.PrefixFrom(netip.AddrFrom4([4]byte(r[10:14])), int(r[14]))
		d.ClientGateway = netip.AddrFrom4([4]byte(r[15:19]))
		d.DHCPGeneration = binary.BigEndian.Uint64(r[19:27])
		d.LeaseGeneration = binary.BigEndian.Uint64(r[27:35])
		copy(d.PlanHash[:], r[35:51])
		d.TrialSeconds = binary.BigEndian.Uint16(r[51:53])
	}
	if a.AgentBoot == (BootID{}) || a.ReportSeq == 0 ||
		(a.HasDirective && !validPathDirective(a.Directive)) ||
		(!a.HasDirective && a.Directive != (PathDirective{})) ||
		(a.HasRouteDirective && (!validRouteDirective(a.RouteDirective) || a.HasDirective)) {
		return ErrBody
	}
	*out = a
	return nil
}

type PathOutcomeStatus uint8

const (
	PathOutcomeNone PathOutcomeStatus = iota
	PathOutcomeAccepted
	PathOutcomeApplied
	PathOutcomeRolledBack
	PathOutcomeRejected
)

type PathOutcome struct {
	ID            uint64
	Status        PathOutcomeStatus
	ObservedBSSID [6]byte
}

func validPathOutcome(o PathOutcome) bool {
	return o.ID != 0 && o.Status >= PathOutcomeAccepted && o.Status <= PathOutcomeRejected &&
		(o.ObservedBSSID == ([6]byte{}) || o.ObservedBSSID[0]&1 == 0)
}

func appendPathOutcomeV3(dst []byte, o PathOutcome) ([]byte, error) {
	if o == (PathOutcome{}) {
		var zero [ReportOutcomeSizeV3]byte
		dst = append(dst, zero[:]...)
		return dst, nil
	}
	if !validPathOutcome(o) {
		return dst, ErrBody
	}
	dst = append(dst, 1)
	dst = binary.BigEndian.AppendUint64(dst, o.ID)
	dst = append(dst, byte(o.Status))
	return append(dst, o.ObservedBSSID[:]...), nil
}

func parsePathOutcomeV3(body []byte) (PathOutcome, error) {
	var o PathOutcome
	if len(body) != ReportOutcomeSizeV3 || body[0] > 1 {
		return o, ErrBody
	}
	if body[0] == 0 {
		for _, b := range body[1:] {
			if b != 0 {
				return o, ErrBody
			}
		}
		return o, nil
	}
	o.ID = binary.BigEndian.Uint64(body[1:9])
	o.Status = PathOutcomeStatus(body[9])
	copy(o.ObservedBSSID[:], body[10:16])
	if !validPathOutcome(o) {
		return PathOutcome{}, ErrBody
	}
	return o, nil
}

// DirectiveGate accepts a directive only once for the pinned controller boot,
// agent boot, Report sequence and exchange. The caller supplies these already
// authenticated values; it must reset the gate on either boot change.
type DirectiveGate struct {
	ControllerBoot BootID
	AgentBoot      BootID
	LastID         uint64
}

func (g *DirectiveGate) Accept(h Header, a AckBodyV3, agentBoot BootID, reportSeq uint64, exchange ExchangeID) (PathDirective, error) {
	if g == nil || h.WireVersion != MaxVersion || h.Type != Ack ||
		h.Boot == (BootID{}) || agentBoot == (BootID{}) ||
		h.Exchange != exchange || exchange == (ExchangeID{}) ||
		a.AgentBoot != agentBoot || a.ReportSeq != reportSeq || reportSeq == 0 {
		return PathDirective{}, ErrStale
	}
	if !a.HasDirective {
		return PathDirective{}, nil
	}
	if !validPathDirective(a.Directive) {
		return PathDirective{}, ErrBody
	}
	if g.ControllerBoot != (BootID{}) && (g.ControllerBoot != h.Boot || g.AgentBoot != agentBoot) {
		return PathDirective{}, ErrStale
	}
	if a.Directive.ID <= g.LastID {
		return PathDirective{}, ErrReplay
	}
	g.ControllerBoot, g.AgentBoot, g.LastID = h.Boot, agentBoot, a.Directive.ID
	return a.Directive, nil
}
