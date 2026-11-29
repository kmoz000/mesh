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
	Source      netip.Addr
	Destination netip.Addr
	pingBinary  string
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
	return LinuxParentForwardVerifier{Source: src, Destination: dst, pingBinary: "ping"}, nil
}

func (v LinuxParentForwardVerifier) Verify(ctx context.Context, ifname string, target ParentAssociation) error {
	if !validTrialAssociation(target) || ifname == "" || !v.Source.IsValid() || !v.Destination.IsValid() ||
		v.Source.Is4() != v.Destination.Is4() || v.Source == v.Destination {
		return ErrParentTrialInvalid
	}
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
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
