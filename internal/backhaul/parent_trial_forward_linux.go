//go:build linux

package backhaul

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"time"
)

// LinuxParentForwardVerifier tests an independently chosen root or target IP
// from the retained backhaul source address. A successful association or PHY
// rate alone never satisfies the forwarding gate. The caller must supply the
// source address already present on the backhaul interface or its bridge.
type LinuxParentForwardVerifier struct {
	Source       netip.Addr
	Destination  netip.Addr
	BridgeMaster string // nonempty bridges need per-port forwarding proof
	pingBinary   string
	routeBinary  string
}

func NewLinuxParentForwardVerifier(source, destination string) (LinuxParentForwardVerifier, error) {
	src, err := netip.ParseAddr(source)
	if err != nil {
		return LinuxParentForwardVerifier{}, err
	}
	dst, err := netip.ParseAddr(destination)
	if err != nil {
		return LinuxParentForwardVerifier{}, err
	}
	if !src.IsValid() || !dst.IsValid() || !src.IsGlobalUnicast() ||
		!dst.IsGlobalUnicast() || src.Is4() != dst.Is4() || src == dst {
		return LinuxParentForwardVerifier{}, ErrParentTrialInvalid
	}
	return LinuxParentForwardVerifier{Source: src, Destination: dst, pingBinary: "ping", routeBinary: "ip"}, nil
}

func (v LinuxParentForwardVerifier) Verify(ctx context.Context, ifname string, target ParentAssociation) error {
	if !validTrialAssociation(target) || ifname == "" || !v.Source.IsValid() || !v.Destination.IsValid() ||
		v.Source.Is4() != v.Destination.Is4() || v.Source == v.Destination {
		return ErrParentTrialInvalid
	}
	// A route through a bridge and a source-bound reply cannot prove the
	// packet crossed this STA: another bridge port may have forwarded it.
	if v.BridgeMaster != "" {
		return fmt.Errorf("backhaul: bridged parent forwarding lacks per-port proof: %w", ErrParentTrialInvalid)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	routeBinary := v.routeBinary
	if routeBinary == "" {
		routeBinary = "ip"
	}
	family := "-4"
	if v.Source.Is6() {
		family = "-6"
	}
	route, err := exec.CommandContext(probeCtx, routeBinary, family, "route", "get",
		v.Destination.String(), "from", v.Source.String()).CombinedOutput()
	if err != nil || !routeUsesParent(string(route), ifname, v.Source.String(), v.Destination.String()) {
		return fmt.Errorf("backhaul: root route does not use parent %s: %w: %s",
			ifname, ErrParentTrialInvalid, strings.TrimSpace(string(route)))
	}
	name := v.pingBinary
	if name == "" {
		name = "ping"
	}
	// BusyBox and iputils both accept -I <source address>, -c, and -W.
	// Binding to the retained source keeps the probe on the existing routed
	// backhaul path even when the STA itself is a bridge port.
	args := []string{"-I", v.Source.String(), "-c", "2", "-W", "1", v.Destination.String()}
	if v.Source.Is6() {
		args = append([]string{"-6"}, args...)
	}
	out, err := exec.CommandContext(probeCtx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("backhaul: source-bound forwarding probe to %s on %s: %w: %s",
			v.Destination, ifname, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func routeUsesParent(route, ifname, source, destination string) bool {
	lines := strings.Split(strings.TrimSpace(route), "\n")
	if len(lines) == 0 || len(lines) > 2 {
		return false
	}
	fields := strings.Fields(lines[0])
	if len(fields) == 0 || fields[0] != destination {
		return false
	}
	var device, src, from string
	for i := 0; i+1 < len(fields); i++ {
		switch fields[i] {
		case "dev":
			if device != "" {
				return false
			}
			device = fields[i+1]
		case "src":
			if src != "" {
				return false
			}
			src = fields[i+1]
		case "from":
			if from != "" {
				return false
			}
			from = fields[i+1]
		}
	}
	return device == ifname && (src == source || from == source) &&
		(src == "" || src == source) && (from == "" || from == source)
}
