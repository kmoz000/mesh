//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"wantasticmesh/internal/iproute"
	"wantasticmesh/internal/nl80211"
)

// parentSourceProbe makes the read-only kernel observations replaceable in
// tests. Discovery never creates an address, route, neighbor or interface.
type parentSourceProbe struct {
	run     func(context.Context, string, ...string) ([]byte, error)
	station func(string) (int, error)
	master  func(string) (string, error)
}

func liveParentSourceProbe() parentSourceProbe {
	return parentSourceProbe{
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
		station: func(name string) (int, error) {
			interfaces, err := nl80211.Interfaces()
			if err != nil {
				return 0, err
			}
			for _, i := range interfaces {
				if i.Name == name && i.Type == nl80211.InterfaceTypeStation && i.HaveFreq && i.FreqMHz != 0 && i.Ifindex > 0 {
					link, err := net.InterfaceByName(name)
					if err == nil && link.Index == i.Ifindex {
						return i.Ifindex, nil
					}
				}
			}
			return 0, errors.New("intended interface is not a live managed station")
		},
		master: func(name string) (string, error) {
			path, err := os.Readlink(filepath.Join("/sys/class/net", name, "master"))
			if errors.Is(err, os.ErrNotExist) {
				return "", nil
			}
			if err != nil {
				return "", err
			}
			return filepath.Base(path), nil
		},
	}
}

func parentRouteSource(route, root string) (source, device string, err error) {
	lines := strings.Split(strings.TrimSpace(route), "\n")
	if len(lines) == 0 || len(lines) > 2 {
		return "", "", errors.New("ambiguous route reply")
	}
	if len(lines) == 2 {
		metadata := strings.Fields(lines[1])
		if len(metadata) == 0 || metadata[0] != "cache" {
			return "", "", errors.New("ambiguous route metadata")
		}
	}
	f := strings.Fields(lines[0])
	if len(f) == 0 || f[0] != root {
		return "", "", errors.New("route destination mismatch")
	}
	for i := 1; i < len(f); i++ {
		if f[i] != "dev" && f[i] != "src" && f[i] != "from" {
			continue
		}
		if i+1 >= len(f) {
			return "", "", errors.New("incomplete route field")
		}
		switch f[i] {
		case "dev":
			if device != "" {
				return "", "", errors.New("duplicate route device")
			}
			device = f[i+1]
		case "src":
			if source != "" {
				return "", "", errors.New("duplicate route source")
			}
			source = f[i+1]
		case "from":
			if source != "" && source != f[i+1] {
				return "", "", errors.New("conflicting route source")
			}
		}
		i++
	}
	if source == "" || device == "" || !iproute.MatchesLookup(route, device, source, root) {
		return "", "", errors.New("route source/device unconfirmed")
	}
	return source, device, nil
}

func parentSourceIsLocal(reply, source string) bool {
	found := 0
	for _, line := range strings.Split(strings.TrimSpace(reply), "\n") {
		f := strings.Fields(line)
		for i := 0; i+1 < len(f); i++ {
			if f[i] != "inet" {
				continue
			}
			prefix, err := netip.ParsePrefix(f[i+1])
			if err == nil && prefix.Addr().String() == source && strings.Contains(" "+line+" ", " scope global ") {
				found++
			}
		}
	}
	return found == 1
}

func validDiscoveryPath(rootIP netip.Addr, station string) bool {
	return rootIP.Is4() && rootIP.IsGlobalUnicast() && station != "" &&
		station == filepath.Base(station) && station != "." && station != ".."
}

func discoverParentSource(ctx context.Context, root, station string, p parentSourceProbe) (string, error) {
	rootIP, err := netip.ParseAddr(root)
	if err != nil || !validDiscoveryPath(rootIP, station) {
		return "", errors.New("invalid explicit root or station")
	}
	if p.run == nil || p.station == nil || p.master == nil {
		return "", errors.New("missing route verifier")
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ifindex, err := p.station(station)
	if err != nil {
		return "", err
	}
	master, err := p.master(station)
	if err != nil {
		return "", err
	}
	if master == station || (master != "" && (master != filepath.Base(master) || master == "." || master == "..")) {
		return "", errors.New("ambiguous station bridge master")
	}
	raw, err := p.run(probe, "ip", "-4", "route", "get", root)
	if err != nil {
		return "", fmt.Errorf("root route lookup: %w", err)
	}
	firstRoute := string(raw)
	source, device, err := parentRouteSource(string(raw), root)
	if err != nil {
		return "", err
	}
	addr, err := netip.ParseAddr(source)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() || addr == rootIP {
		return "", errors.New("kernel selected a non-local or invalid source")
	}
	if (master == "" && device != station) || (master != "" && device != master) {
		return "", errors.New("root route uses unrelated management or overlay interface")
	}
	raw, err = p.run(probe, "ip", "-4", "-o", "addr", "show", "dev", device)
	if err != nil || !parentSourceIsLocal(string(raw), source) {
		return "", errors.New("selected source is not a unique local address on owned path")
	}
	bridgeRun := func(name string, args ...string) ([]byte, error) { return p.run(probe, name, args...) }
	if master != "" && !iproute.BridgeEgress(firstRoute, source, root, master, station, bridgeRun) {
		return "", errors.New("root bridge forwarding does not select intended station")
	}
	raw, err = p.run(probe, "ip", "-4", "route", "get", root, "from", source)
	if err != nil || !iproute.MatchesLookup(string(raw), device, source, root) {
		return "", errors.New("source-bound root route changed")
	}
	if master != "" && !iproute.BridgeEgress(string(raw), source, root, master, station, bridgeRun) {
		return "", errors.New("source-bound bridge egress changed")
	}
	// A freshly created VIF can reuse the old station name and IP. Keep
	// the station and bridge identity consistent across both route reads.
	finalIndex, err := p.station(station)
	if err != nil || finalIndex != ifindex {
		return "", errors.New("station changed during source discovery")
	}
	finalMaster, err := p.master(station)
	if err != nil || finalMaster != master {
		return "", errors.New("station bridge changed during source discovery")
	}
	return source, nil
}
