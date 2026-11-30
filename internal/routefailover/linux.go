//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LinuxOps uses the platform's iproute2 command only on a selected-path
// transition. Association and packet handling remain in-process.
type LinuxOps struct{}

func ip(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("ip %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (LinuxOps) HasAddress(ifname, cidr string) (bool, error) {
	_, err := os.Stat(filepath.Join("/sys/class/net", ifname))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return false, err
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false, err
	}
	for _, addr := range addrs {
		if addr.String() == cidr {
			return true, nil
		}
	}
	return false, nil
}

func (LinuxOps) AddressOwners(host string) ([]string, error) {
	want := net.ParseIP(host).To4()
	if want == nil {
		return nil, fmt.Errorf("routefailover: invalid IPv4 address %q", host)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var owners []string
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("inspect %s addresses: %w", iface.Name, err)
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if ok && ipnet.IP.To4().Equal(want) {
				owners = append(owners, iface.Name)
				break
			}
		}
	}
	return owners, nil
}

func (LinuxOps) AddAddress(ifname, cidr string) error {
	_, err := ip("-4", "address", "add", cidr, "dev", ifname)
	return err
}

func (LinuxOps) DelAddress(ifname, cidr string) error {
	_, err := ip("-4", "address", "del", cidr, "dev", ifname)
	return err
}

func (LinuxOps) ReplaceDefault(route Route) error {
	_, err := ip("-4", "route", "replace", "default", "via", route.Gateway,
		"dev", route.Device, "metric", strconv.Itoa(route.Metric))
	return err
}

func (LinuxOps) ReplaceHost(host string, route Route) error {
	_, err := ip("-4", "route", "replace", host+"/32", "via", route.Gateway,
		"dev", route.Device, "metric", strconv.Itoa(route.Metric))
	return err
}

func (LinuxOps) AddHost(host string, route Route) error {
	_, err := ip("-4", "route", "add", host+"/32", "via", route.Gateway,
		"dev", route.Device, "metric", strconv.Itoa(route.Metric))
	return err
}

func (LinuxOps) DeleteHost(host string, route Route) error {
	_, err := ip("-4", "route", "del", host+"/32", "via", route.Gateway,
		"dev", route.Device, "metric", strconv.Itoa(route.Metric), "proto", "boot")
	return err
}

func (LinuxOps) HostRoutes(host string) ([]Route, error) {
	out, err := ip("-4", "route", "show", "exact", host+"/32")
	if err != nil {
		return nil, err
	}
	return parseHostRoutes(host, out)
}

func parseHostRoutes(host, out string) ([]Route, error) {
	var routes []Route
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != host && fields[0] != host+"/32" {
			return nil, fmt.Errorf("routefailover: unexpected service host route %q", line)
		}
		var route Route
		var hasMetric, hasProto, hasTable, hasLinkdown bool
		for i := 1; i < len(fields); i++ {
			switch fields[i] {
			case "via", "dev", "metric", "proto", "table":
				if i+1 >= len(fields) {
					return nil, fmt.Errorf("routefailover: incomplete service host route %q", line)
				}
				key := fields[i]
				i++
				switch key {
				case "via":
					if route.Gateway != "" {
						return nil, fmt.Errorf("routefailover: duplicate service host gateway %q", line)
					}
					route.Gateway = fields[i]
				case "dev":
					if route.Device != "" {
						return nil, fmt.Errorf("routefailover: duplicate service host device %q", line)
					}
					route.Device = fields[i]
				case "metric":
					if hasMetric {
						return nil, fmt.Errorf("routefailover: duplicate service host metric %q", line)
					}
					hasMetric = true
					var err error
					route.Metric, err = strconv.Atoi(fields[i])
					if err != nil {
						return nil, fmt.Errorf("routefailover: invalid service host route metric %q", line)
					}
				case "proto":
					if hasProto || fields[i] != "boot" {
						return nil, fmt.Errorf("routefailover: foreign service host protocol %q", line)
					}
					hasProto = true
				case "table":
					if hasTable || fields[i] != "main" {
						return nil, fmt.Errorf("routefailover: foreign service host table %q", line)
					}
					hasTable = true
				}
			case "linkdown":
				if hasLinkdown {
					return nil, fmt.Errorf("routefailover: duplicate linkdown observation %q", line)
				}
				hasLinkdown = true
			default:
				return nil, fmt.Errorf("routefailover: unsupported service host route attribute %q", line)
			}
		}
		if route.Gateway == "" || route.Device == "" || !hasMetric {
			return nil, fmt.Errorf("routefailover: incomplete service host route %q", line)
		}
		routes = append(routes, route)
	}
	return routes, nil
}

func (LinuxOps) VerifyStandbyDefault(route Route, cfg Config) error {
	return inspectMoveRoutes(route.Device, cfg.Address, cfg.ServiceHost, cfg.Gateway, cfg.Metric, &route)
}

func (LinuxOps) PreMoveSafe(ifname, cidr, host, gateway string, metric int) error {
	return inspectMoveRoutes(ifname, cidr, host, gateway, metric, nil)
}

func inspectMoveRoutes(ifname, cidr, host, gateway string, metric int, observed *Route) error {
	matched := false
	prefix := netip.MustParsePrefix(cidr)
	address := prefix.Addr().String()
	connected := prefix.Masked().String()
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return err
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return err
	}
	var independent []netip.Prefix
	for _, addr := range addrs {
		p, err := netip.ParsePrefix(addr.String())
		if err != nil || !p.Addr().Is4() || p.Addr() == prefix.Addr() {
			continue
		}
		if p.Contains(prefix.Addr()) || prefix.Contains(p.Addr()) {
			return fmt.Errorf("routefailover: secondary IPv4 address on %s overlaps moved prefix", ifname)
		}
		independent = append(independent, p)
	}
	out, err := ip("-4", "route", "show", "table", "all", "dev", ifname)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		for _, field := range fields {
			if field == "nexthop" || field == "encap" || field == "nhid" {
				return fmt.Errorf("routefailover: complex route on %s may depend on moved address: %q", ifname, line)
			}
		}
		contains := func(key, value string) bool {
			for i := 0; i+1 < len(fields); i++ {
				if fields[i] == key && fields[i+1] == value {
					return true
				}
			}
			return false
		}
		kernel := contains("proto", "kernel") && contains("src", address)
		// The kernel's connected and local/broadcast footprint is recreated
		// when the same address is installed on the target interface.
		if fields[0] == connected && kernel && contains("scope", "link") &&
			!contains("table", "local") {
			continue
		}
		if len(fields) > 1 && (fields[0] == "local" || fields[0] == "broadcast") &&
			kernel && contains("table", "local") &&
			(fields[0] == "local" && contains("scope", "host") || fields[0] == "broadcast" && contains("scope", "link")) {
			local, err := netip.ParseAddr(fields[1])
			if err == nil && prefix.Contains(local) {
				continue
			}
		}
		// The exact dedicated main-table route is explicitly moved.
		if (fields[0] == host || fields[0] == host+"/32") &&
			!contains("table", "local") && !hasNonMainTable(fields) &&
			contains("via", gateway) && contains("metric", strconv.Itoa(metric)) &&
			!hasRouteSource(fields) {
			continue
		}
		if fields[0] == "default" && independentDefault(fields, ifname, independent) {
			if observed != nil && contains("via", observed.Gateway) &&
				(contains("metric", strconv.Itoa(observed.Metric)) || observed.Metric == 0 && !containsField(fields, "metric")) {
				matched = true
			}
			continue
		}
		if fields[0] == "default" || contains("src", address) || contains("prefsrc", address) {
			return fmt.Errorf("routefailover: route on %s may depend on moved address: %q", ifname, line)
		}
		for _, p := range independent {
			source := p.Addr().String()
			if fields[0] == p.Masked().String() && contains("proto", "kernel") &&
				contains("scope", "link") && contains("src", source) {
				goto safeRoute
			}
			if fields[0] == p.Masked().String() && contains("scope", "link") &&
				!containsField(fields, "via") && (!hasRouteSource(fields) || contains("src", source)) {
				goto safeRoute
			}
			if len(fields) > 1 && (fields[0] == "local" || fields[0] == "broadcast") &&
				contains("proto", "kernel") && contains("table", "local") && contains("src", source) {
				local, err := netip.ParseAddr(fields[1])
				if err == nil && p.Contains(local) {
					goto safeRoute
				}
			}
			for i := 0; i+1 < len(fields); i++ {
				if fields[i] == "via" {
					gw, err := netip.ParseAddr(fields[i+1])
					if err == nil && p.Contains(gw) && (!hasRouteSource(fields) || contains("src", source)) {
						goto safeRoute
					}
				}
			}
		}
		return fmt.Errorf("routefailover: route on %s may depend on moved address: %q", ifname, line)
	safeRoute:
	}
	if observed != nil && !matched {
		return fmt.Errorf("routefailover: standby default changed during observation on %s", ifname)
	}
	return nil
}

// independentDefault only accepts an ordinary main-table gateway reached through
// a retained IPv4 subnet. A default with an explicit source must use that
// retained address. The route dump is already restricted to ifname.
func independentDefault(fields []string, ifname string, retained []netip.Prefix) bool {
	if len(fields) < 3 || fields[0] != "default" || len(fields)%2 == 0 {
		return false
	}
	var gw, src netip.Addr
	seen := make(map[string]bool)
	for i := 1; i < len(fields); i += 2 {
		key, value := fields[i], fields[i+1]
		if seen[key] {
			return false
		}
		seen[key] = true
		switch key {
		case "via", "src":
			addr, err := netip.ParseAddr(value)
			if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() {
				return false
			}
			if key == "via" {
				gw = addr
			} else {
				src = addr
			}
		case "dev":
			if value != ifname {
				return false
			}
		case "proto":
			if value != "boot" && value != "static" && value != "dhcp" {
				return false
			}
		case "metric":
			if _, err := strconv.ParseUint(value, 10, 32); err != nil {
				return false
			}
		case "table":
			if value != "main" {
				return false
			}
		default:
			return false
		}
	}
	for _, p := range retained {
		if p.Contains(gw) && gw != p.Addr() && (!src.IsValid() || src == p.Addr()) {
			return true
		}
	}
	return false
}

func hasRouteSource(fields []string) bool {
	for _, field := range fields {
		if field == "src" || field == "prefsrc" {
			return true
		}
	}
	return false
}

func containsField(fields []string, want string) bool {
	for _, field := range fields {
		if field == want {
			return true
		}
	}
	return false
}

func hasNonMainTable(fields []string) bool {
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "table" && fields[i+1] != "main" {
			return true
		}
	}
	return false
}

func (LinuxOps) DefaultRoutes() ([]Route, error) {
	out, err := ip("-4", "route", "show", "default")
	if err != nil {
		return nil, err
	}
	return parseDefaultRoutes(out)
}

func (LinuxOps) AllDefaultRoutes() ([]Route, error) {
	out, err := ip("-4", "route", "show", "table", "all", "default")
	if err != nil {
		return nil, err
	}
	return parseDefaultRoutes(out)
}

func parseDefaultRoutes(out string) ([]Route, error) {
	var routes []Route
	var err error
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 1 || fields[0] != "default" {
			return nil, fmt.Errorf("routefailover: unexpected default route %q", line)
		}
		var route Route
		for i := 1; i+1 < len(fields); i++ {
			switch fields[i] {
			case "via":
				route.Gateway = fields[i+1]
			case "dev":
				route.Device = fields[i+1]
			case "metric":
				route.Metric, err = strconv.Atoi(fields[i+1])
				if err != nil {
					return nil, fmt.Errorf("routefailover: invalid metric in %q", line)
				}
			}
		}
		if route.Gateway == "" || route.Device == "" {
			return nil, fmt.Errorf("routefailover: incomplete default route %q", line)
		}
		routes = append(routes, route)
	}
	return routes, nil
}
