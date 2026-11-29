//go:build linux

package mloap

import (
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/hostapd"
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
	return exec.Command(name, args...).CombinedOutput()
}

func fieldEquals(reply, key, want string) bool {
	f := strings.Fields(reply)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == key && f[i+1] == want {
			return true
		}
	}
	return false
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
	routeFields := strings.Fields(string(route))
	if err != nil || len(routeFields) == 0 || routeFields[0] != p.PeerIP ||
		!fieldEquals(string(route), "dev", p.Bridge) ||
		!fieldEquals(string(route), "src", p.SourceIP) {
		return ErrFallback
	}
	_, err = p.command("ping", "-c", "1", "-W", strconv.Itoa(2), "-I", p.SourceIP, p.PeerIP)
	if err != nil {
		return ErrFallback
	}
	return nil
}
