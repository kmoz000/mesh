package wmproto

// RouteGate enforces prepare -> commit -> withdraw for one controller/agent
// boot pair. It consumes already authenticated Ack headers bound to the exact
// Report exchange; a new controller epoch requires a separate reset.
type RouteGate struct {
	ControllerBoot  BootID
	AgentBoot       BootID
	LastID          uint64
	Phase           RoutePhase
	PlanHash        [16]byte
	DHCPGeneration  uint64
	LeaseGeneration uint64
}

func (g *RouteGate) Accept(h Header, a AckBodyV3, agentBoot BootID, reportSeq uint64, exchange ExchangeID) (RouteDirective, error) {
	if g == nil || h.WireVersion != 3 || h.Type != Ack ||
		h.Boot == (BootID{}) || agentBoot == (BootID{}) ||
		h.Exchange != exchange || exchange == (ExchangeID{}) ||
		a.AgentBoot != agentBoot || a.ReportSeq != reportSeq || reportSeq == 0 {
		return RouteDirective{}, ErrStale
	}
	if !a.HasRouteDirective {
		return RouteDirective{}, nil
	}
	d := a.RouteDirective
	if !validRouteDirective(d) || a.HasDirective {
		return RouteDirective{}, ErrBody
	}
	if g.ControllerBoot != (BootID{}) && (g.ControllerBoot != h.Boot || g.AgentBoot != agentBoot) {
		return RouteDirective{}, ErrStale
	}
	switch d.Phase {
	case RoutePrepare:
		if d.ID <= g.LastID || g.Phase == RoutePrepare || g.Phase == RouteCommit {
			return RouteDirective{}, ErrReplay
		}
	case RouteCommit, RouteWithdraw:
		if d.ID != g.LastID || g.Phase == 0 || g.Phase == RouteWithdraw ||
			(d.Phase == RouteCommit && g.Phase != RoutePrepare) ||
			d.PlanHash != g.PlanHash || d.DHCPGeneration != g.DHCPGeneration ||
			d.LeaseGeneration != g.LeaseGeneration {
			return RouteDirective{}, ErrReplay
		}
	default:
		return RouteDirective{}, ErrBody
	}
	g.ControllerBoot, g.AgentBoot = h.Boot, agentBoot
	g.LastID, g.Phase = d.ID, d.Phase
	g.PlanHash = d.PlanHash
	g.DHCPGeneration, g.LeaseGeneration = d.DHCPGeneration, d.LeaseGeneration
	return d, nil
}
