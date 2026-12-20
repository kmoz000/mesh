//go:build linux

package mloap

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

// PrivateBridge binds the trial bridge to its kernel instance, to an optional
// isolated test address and to the route needed for independent management.
type PrivateBridge struct {
	BootID              string `json:"boot_id"`
	IfIndex             int    `json:"ifindex"`
	MLDInterface        string `json:"mld_interface"`
	EndpointCIDR        string `json:"endpoint_ipv4_cidr,omitempty"`
	ManagementPeer      string `json:"management_peer"`
	ManagementInterface string `json:"management_interface"`
}

// Verify checks isolation without changing a bridge, address, route or radio.
// Before attachment the MLD may be free. Afterwards it must be the sole port.
func (b PrivateBridge) Verify(p Profile, f FallbackProbe, mayBeEmpty bool) error {
	if !validToken(b.MLDInterface, 15) || !validToken(b.ManagementInterface, 15) || p.Validate() != nil || !validToken(f.Interface, 15) || !validToken(f.Radio, 15) || !validToken(f.Bridge, 15) ||
		b.MLDInterface == p.Bridge || b.ManagementInterface == p.Bridge || b.ManagementInterface == b.MLDInterface ||
		b.IfIndex <= 0 || b.BootID == "" || b.BootID != readValue("/proc/sys/kernel/random/boot_id") || p.Bridge == f.Bridge || p.Bridge == "br-lan" {
		return fmt.Errorf("invalid private trial bridge identity: %w", ErrLinuxOwnership)
	}
	peer, err := netip.ParseAddr(b.ManagementPeer)
	if err != nil || !peer.IsGlobalUnicast() {
		return errors.New("private bridge needs independent unicast management peer")
	}
	if b.EndpointCIDR != "" {
		cidr, err := netip.ParsePrefix(b.EndpointCIDR)
		if err != nil || !cidr.Addr().Is4() || !cidr.Addr().IsGlobalUnicast() || cidr.Contains(peer) {
			return errors.New("invalid or overlapping private endpoint prefix")
		}
		for _, ip := range []string{f.SourceIP, f.PeerIP} {
			if a, err := netip.ParseAddr(ip); err != nil || cidr.Contains(a) {
				return errors.New("private endpoint overlaps fallback or fallback IP invalid")
			}
		}
	}
	sys := f.SysRoot
	if sys == "" {
		sys = "/sys/class/net"
	}
	base := filepath.Join(sys, p.Bridge)
	idx, err := positiveIndex(filepath.Join(base, "ifindex"))
	if err != nil || idx != b.IfIndex {
		return ErrLinuxOwnership
	}
	if st, err := os.Stat(filepath.Join(base, "bridge")); err != nil || !st.IsDir() {
		return ErrLinuxOwnership
	}
	if _, err := os.Lstat(filepath.Join(base, "master")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("private bridge has a master or cannot be inspected")
	}
	ports, err := os.ReadDir(filepath.Join(base, "brif"))
	if err != nil {
		return err
	}
	attached := len(ports) == 1 && ports[0].Name() == b.MLDInterface && linkBase(filepath.Join(sys, b.MLDInterface, "master")) == p.Bridge
	if !attached && !(mayBeEmpty && len(ports) == 0 && noMaster(sys, b.MLDInterface)) {
		return errors.New("private bridge has unexpected membership")
	}
	fallbackPhy := linkBase(filepath.Join(sys, f.Interface, "phy80211"))
	if fallbackPhy == "" || fallbackPhy != linkBase(filepath.Join(sys, f.Radio, "phy80211")) {
		return errors.New("fallback physical radio identity unverified")
	}
	seen := map[string]bool{fallbackPhy: true}
	for _, l := range p.Links {
		phy := linkBase(filepath.Join(sys, l.Radio, "phy80211"))
		if phy == "" || seen[phy] || phy != linkBase(filepath.Join(sys, l.Interface, "phy80211")) || l.Interface == b.ManagementInterface {
			return errors.New("trial radios are not disjoint from fallback")
		}
		seen[phy] = true
	}
	addr, err := f.command("ip", "-o", "addr", "show", "dev", p.Bridge)
	if err != nil {
		return err
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(addr)), "\n") {
		if line == "" {
			continue
		}
		v := strings.Fields(line)
		if len(v) < 4 || v[1] != p.Bridge {
			return errors.New("unknown private bridge address record")
		}
		prefix, err := netip.ParsePrefix(v[3])
		if err != nil {
			return err
		}
		if v[2] == "inet6" && prefix.Addr().Is6() && prefix.Addr().IsLinkLocalUnicast() {
			continue
		}
		if v[2] != "inet" || v[3] != b.EndpointCIDR || found {
			return errors.New("unexpected address on private bridge")
		}
		found = true
	}
	if found != (b.EndpointCIDR != "") {
		return errors.New("private bridge endpoint missing")
	}
	for _, family := range []string{"-4", "-6"} {
		routes, err := f.command("ip", family, "route", "show", "table", "all", "dev", p.Bridge)
		if err != nil {
			return err
		}
		for _, field := range strings.Fields(string(routes)) {
			if field == "default" || field == "0.0.0.0/0" || field == "::/0" {
				return errors.New("private bridge owns a default route")
			}
		}
	}
	route, err := f.command("ip", "route", "get", b.ManagementPeer)
	if err != nil {
		return err
	}
	fields := strings.Fields(string(route))
	if len(fields) < 3 || fields[0] != b.ManagementPeer {
		return errors.New("unexpected management route")
	}
	for i := 1; i+1 < len(fields); i++ {
		if fields[i] == "dev" && fields[i+1] == b.ManagementInterface {
			return nil
		}
	}
	return errors.New("management route does not use its declared independent interface")
}

func noMaster(sys, name string) bool {
	if _, err := os.Stat(filepath.Join(sys, name, "ifindex")); err != nil {
		return false
	}
	_, err := os.Lstat(filepath.Join(sys, name, "master"))
	return errors.Is(err, os.ErrNotExist)
}
