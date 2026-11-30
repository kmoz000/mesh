//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// A socket bound to a bridge can traverse either member. Only a standalone
// Ethernet device, or a single VLAN on such a device, proves the wired path.
func wiredParent(netRoot, name string) (string, error) {
	dir := filepath.Join(netRoot, name)
	if err := standalonePort(dir); err != nil {
		return "", err
	}
	lower, err := filepath.Glob(filepath.Join(dir, "lower_*"))
	if err != nil {
		return "", err
	}
	parent := name
	if len(lower) != 0 {
		event, err := os.ReadFile(filepath.Join(dir, "uevent"))
		if err != nil || len(lower) != 1 || !strings.Contains("\n"+string(event)+"\n", "\nDEVTYPE=vlan\n") {
			return "", fmt.Errorf("%s is not a single VLAN over Ethernet", name)
		}
		parent = strings.TrimPrefix(filepath.Base(lower[0]), "lower_")
		dir = filepath.Join(netRoot, parent)
		if err := standalonePort(dir); err != nil {
			return "", err
		}
	}
	kind, err := os.ReadFile(filepath.Join(dir, "type"))
	if err != nil || strings.TrimSpace(string(kind)) != "1" {
		return "", fmt.Errorf("%s is not Ethernet", parent)
	}
	if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
		return "", fmt.Errorf("wired parent %s has no device backing: %w", parent, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "phy80211")); !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("wired parent %s is wireless or cannot be identified", parent)
	}
	return parent, nil
}

func standalonePort(dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, "master")); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("service interface %s has a master or cannot be verified", filepath.Base(dir))
	}
	return nil
}

type wiredDevice struct {
	index, parentIndex int
	mac, parentMAC     string
}

func readWiredDevice(name string) (wiredDevice, error) {
	parent, err := wiredParent("/sys/class/net", name)
	if err != nil {
		return wiredDevice{}, err
	}
	dev, err := net.InterfaceByName(name)
	if err != nil {
		return wiredDevice{}, err
	}
	physical, err := net.InterfaceByName(parent)
	if err != nil {
		return wiredDevice{}, err
	}
	if len(dev.HardwareAddr) != 6 || len(physical.HardwareAddr) != 6 {
		return wiredDevice{}, fmt.Errorf("invalid Ethernet address on %s", name)
	}
	return wiredDevice{dev.Index, physical.Index, dev.HardwareAddr.String(), physical.HardwareAddr.String()}, nil
}

func pinWiredServicePaths(cfg Config) (func(context.Context, Config) error, error) {
	wired, err := readWiredDevice(cfg.MLO)
	if err != nil {
		return nil, err
	}
	station, err := readStationDevice(cfg.Single)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, cfg Config) error {
		live, err := readWiredDevice(cfg.MLO)
		if err != nil {
			return err
		}
		if live != wired {
			return fmt.Errorf("wired service interface %s changed", cfg.MLO)
		}
		if err := standalonePort(filepath.Join("/sys/class/net", cfg.Single)); err != nil {
			return err
		}
		current, err := readStationDevice(cfg.Single)
		if err != nil {
			return err
		}
		if current != station {
			return fmt.Errorf("wireless standby %s changed", cfg.Single)
		}
		return verifyStationLink(ctx, cfg.Single, false, false)
	}, nil
}
