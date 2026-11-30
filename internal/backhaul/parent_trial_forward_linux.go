//go:build linux

package backhaul

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"time"

	"wantasticmesh/internal/iproute"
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
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	family := "-4"
	if v.Source.Is6() {
		family = "-6"
	}
	run := func(name string, args ...string) ([]byte, error) {
		if name == "ip" && v.routeBinary != "" {
			name = v.routeBinary
		}
		return exec.CommandContext(probeCtx, name, args...).CombinedOutput()
	}
	routeDev := ifname
	if v.BridgeMaster != "" {
		routeDev = v.BridgeMaster
	}
	readRoute := func() (string, error) {
		out, err := run("ip", family, "route", "get", v.Destination.String(), "from", v.Source.String())
		if err != nil || !iproute.MatchesLookup(string(out), routeDev, v.Source.String(), v.Destination.String()) {
			return "", fmt.Errorf("backhaul: root route does not use parent %s: %w: %s",
				ifname, ErrParentTrialInvalid, strings.TrimSpace(string(out)))
		}
		return string(out), nil
	}
	route, err := readRoute()
	if err != nil {
		return err
	}
	name := v.pingBinary
	if name == "" {
		name = "ping"
	}
	// BusyBox and iputils both accept -I <source address>, -c, and -W.
	// Binding to the retained source keeps the probe on the existing routed
	// backhaul path even when the STA itself is a bridge port.
	ping := func() ([]byte, error) {
		args := []string{"-I", v.Source.String(), "-c", "1", "-W", "1", v.Destination.String()}
		if v.Source.Is6() {
			args = append([]string{"-6"}, args...)
		}
		return run(name, args...)
	}
	provePort := func(route string) bool {
		return iproute.BridgeEgress(route, v.Source.String(), v.Destination.String(), v.BridgeMaster, ifname, run)
	}
	if v.BridgeMaster != "" && !provePort(route) {
		// A cold ARP/ND cache is common just after association. A single
		// warm-up packet can populate it but does not count as forwarding proof.
		_, _ = ping()
		route, err = readRoute()
		if err != nil || !provePort(route) {
			return fmt.Errorf("backhaul: bridged parent lacks per-port proof: %w", ErrParentTrialInvalid)
		}
	}
	// Both replies are required. A two-packet ping can exit successfully
	// after a single reply, and some QSDK BusyBox builds only accept integer
	// intervals. Pace two one-shot probes here, within the same context.
	for i := 0; i < 2; i++ {
		if i != 0 {
			select {
			case <-probeCtx.Done():
				return probeCtx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		out, err := ping()
		if err != nil {
			return fmt.Errorf("backhaul: source-bound forwarding probe to %s on %s: %w: %s",
				v.Destination, ifname, err, strings.TrimSpace(string(out)))
		}
	}
	if v.BridgeMaster != "" {
		route, err = readRoute()
		if err != nil || !provePort(route) {
			return fmt.Errorf("backhaul: bridge forwarding port changed during probe: %w", ErrParentTrialInvalid)
		}
	}
	return nil
}
