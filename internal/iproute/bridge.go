package iproute

import (
	"net"
	"net/netip"
	"slices"
	"strings"
)

// BridgeEgress follows a source-bound kernel lookup through its next-hop
// neighbor to the unique learned port on the bridge. The route to a bridge
// by itself cannot distinguish the radio from a parallel Ethernet uplink.
func BridgeEgress(route, source, destination, bridge, port string, run func(string, ...string) ([]byte, error)) bool {
	if port == "" || bridge == port || run == nil || !MatchesLookup(route, bridge, source, destination) {
		return false
	}
	dst, err := netip.ParseAddr(destination)
	if err != nil {
		return false
	}
	nextHop := destination
	fields := strings.Fields(strings.SplitN(route, "\n", 2)[0])
	via := false
	for i, value := range fields {
		if value != "via" {
			continue
		}
		if via || i+1 >= len(fields) {
			return false
		}
		gateway, err := netip.ParseAddr(fields[i+1])
		if err != nil || gateway.Is4() != dst.Is4() {
			return false
		}
		nextHop, via = gateway.String(), true
	}
	family := "-4"
	if dst.Is6() {
		family = "-6"
	}
	neigh, err := run("ip", family, "neigh", "show", "to", nextHop, "dev", bridge)
	if err != nil {
		return false
	}
	mac := neighborMAC(string(neigh), nextHop)
	if mac == "" {
		return false
	}
	fdb, err := run("bridge", "fdb", "show", "br", bridge)
	return err == nil && uniqueBridgePort(string(fdb), mac, bridge, port)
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
			if err == nil && len(mac) == 6 && [6]byte(mac) != [6]byte{} && mac[0]&1 == 0 {
				switch fields[len(fields)-1] {
				case "REACHABLE", "STALE", "DELAY", "PROBE", "PERMANENT":
					return mac.String()
				}
			}
		}
	}
	return ""
}

func uniqueBridgePort(reply, mac, bridge, ifname string) bool {
	found := false
	for _, line := range strings.Split(reply, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.EqualFold(f[0], mac) || f[1] != "dev" {
			continue
		}
		for i := 3; i+1 < len(f); i++ {
			if f[i] == "master" && f[i+1] == bridge {
				if f[2] != ifname || slices.Contains(f[3:], "permanent") || slices.Contains(f[3:], "local") {
					return false
				}
				found = true
			}
		}
	}
	return found
}
