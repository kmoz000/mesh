//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"net"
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

func (LinuxOps) DefaultRoutes() ([]Route, error) {
	out, err := ip("-4", "route", "show", "default")
	if err != nil {
		return nil, err
	}
	var routes []Route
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
