//go:build linux

package mloap

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/iproute"
)

var ErrFallback = errors.New("mloap: independent fallback forwarding is unproved")

// FallbackProbe requires a known stock AP, source address and peer. A sourced
// ICMP reply plus the exact route and AP identity provides local forwarding
// evidence before, during and after the MLO BSS trial. The caller must choose
// a peer on the independent fallback path.
type FallbackProbe struct {
	Interface    string  `json:"interface"`
	Radio        string  `json:"radio"`
	Bridge       string  `json:"bridge"`
	BSSID        [6]byte `json:"bssid"`
	FrequencyMHz int     `json:"frequency_mhz"`
	SourceIP     string  `json:"source_ip"`
	PeerIP       string  `json:"peer_ip"`
	SysRoot      string  `json:"sys_root,omitempty"`
	GlobalSocket string  `json:"global_socket,omitempty"`
	Command      func(string, ...string) ([]byte, error)
}

func (p FallbackProbe) command(name string, args ...string) ([]byte, error) {
	if p.Command != nil {
		return p.Command(name, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func (p FallbackProbe) Verify() error {
	if !validToken(p.Interface, 15) || !validToken(p.Radio, 15) ||
		!validToken(p.Bridge, 15) || !validMAC(p.BSSID) ||
		p.FrequencyMHz < 2400 || p.FrequencyMHz > 7125 ||
		net.ParseIP(p.SourceIP).To4() == nil || net.ParseIP(p.PeerIP).To4() == nil ||
		p.SourceIP == p.PeerIP {
		return ErrFallback
	}
	sysroot := p.SysRoot
	if sysroot == "" {
		sysroot = "/sys/class/net"
	}
	global := p.GlobalSocket
	if global == "" {
		global = "/var/run/hostapd/global"
	}
	if readValue(filepath.Join(sysroot, p.Interface, "address")) != macString(p.BSSID) ||
		linkBase(filepath.Join(sysroot, p.Interface, "master")) != p.Bridge {
		return ErrFallback
	}
	socket := filepath.Join(filepath.Dir(filepath.Dir(global)), "hostapd-"+p.Radio, p.Interface)
	if privateRootSocket(socket) != nil {
		return ErrFallback
	}
	c, err := hostapd.Open(socket)
	if err != nil {
		return ErrFallback
	}
	defer c.Close()
	status, err := c.Request("STATUS", 500*time.Millisecond)
	if err != nil || !strings.Contains("\n"+status+"\n", "\nstate=ENABLED\n") {
		return ErrFallback
	}
	identity, err := hostapd.ParseAPIdentity(status, status, time.Now())
	if err != nil || identity.BSSID != p.BSSID || identity.FrequencyMHz != p.FrequencyMHz {
		return ErrFallback
	}
	addr, err := p.command("ip", "-4", "addr", "show", "dev", p.Bridge)
	if err != nil || !regexp.MustCompile(`(?m)\binet\s+`+regexp.QuoteMeta(p.SourceIP)+`/[0-9]+\b`).Match(addr) {
		return ErrFallback
	}
	route, err := p.command("ip", "-4", "route", "get", p.PeerIP, "from", p.SourceIP)
	if err != nil || !iproute.MatchesLookup(string(route), p.Bridge, p.SourceIP, p.PeerIP) {
		return ErrFallback
	}
	_, err = p.command("ping", "-c", "1", "-W", strconv.Itoa(2), "-I", p.SourceIP, p.PeerIP)
	if err != nil {
		return ErrFallback
	}
	nextHop := p.PeerIP
	fields := strings.Fields(strings.SplitN(string(route), "\n", 2)[0])
	for i, value := range fields {
		if value == "via" {
			if i+1 >= len(fields) || net.ParseIP(fields[i+1]).To4() == nil {
				return ErrFallback
			}
			nextHop = fields[i+1]
			break
		}
	}
	// Bridge routing alone cannot distinguish the fallback radio from the
	// MLD attached to the same bridge. Follow the actual next-hop MAC.
	neigh, err := p.command("ip", "-4", "neigh", "show", "to", nextHop, "dev", p.Bridge)
	if err != nil {
		return ErrFallback
	}
	hw := neighborMAC(string(neigh), nextHop)
	if hw == "" {
		return ErrFallback
	}
	fdb, err := p.command("bridge", "fdb", "show", "br", p.Bridge)
	if err != nil || !fallbackPort(string(fdb), hw, p.Bridge, p.Interface) {
		return ErrFallback
	}
	return nil
}

func neighborMAC(reply, nextHop string) string {
	line := strings.TrimSpace(reply)
	fields := strings.Fields(line)
	if strings.Contains(line, "\n") || len(fields) < 4 || fields[0] != nextHop {
		return ""
	}
	for i := 1; i+1 < len(fields); i++ {
		if fields[i] == "lladdr" {
			mac, err := net.ParseMAC(fields[i+1])
			if err == nil && len(mac) == 6 && validMAC([6]byte(mac)) {
				switch fields[len(fields)-1] {
				case "REACHABLE", "STALE", "DELAY", "PROBE", "PERMANENT":
					return mac.String()
				}
			}
		}
	}
	return ""
}

func fallbackPort(reply, mac, bridge, ifname string) bool {
	found := false
	for _, line := range strings.Split(reply, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.EqualFold(f[0], mac) || f[1] != "dev" {
			continue
		}
		for i := 3; i+1 < len(f); i++ {
			if f[i] == "master" && f[i+1] == bridge {
				if f[2] != ifname {
					return false
				}
				found = true
			}
		}
	}
	return found
}
