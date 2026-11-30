//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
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

var errWiredWithdrawalHint = errors.New("wired carrier and service host route absent")

func (m *Manager) wiredCarrierDown() bool {
	b, err := os.ReadFile(filepath.Join("/sys/class/net", m.cfg.MLO, "carrier"))
	return err == nil && strings.TrimSpace(string(b)) == "0"
}

// This path is available only to the worker that adopted a complete primary.
// It never adopts missing or partial state after a process restart.
func (m *Manager) recoverWithdrawnWired(ctx context.Context, p ServicePolicy, check serviceCheck, verify func(context.Context, Config) error, label string, log func(string)) (bool, error) {
	if m.Selected() != m.cfg.MLO || m.hostOps == nil {
		return false, nil
	}
	if !m.wiredCarrierDown() {
		return false, nil
	}
	state, err := m.route()
	if err != nil || state.hasManaged {
		return false, err
	}
	owners, err := m.ops.AddressOwners(netip.MustParsePrefix(m.cfg.Address).Addr().String())
	if err != nil || len(owners) != 1 || owners[0] != m.cfg.MLO {
		return false, err
	}
	exact, err := m.address(m.cfg.MLO)
	if err != nil || !exact {
		return false, err
	}
	if err := verify(ctx, m.cfg); err != nil {
		return true, err
	}
	owners, err = m.ops.AddressOwners(p.StandbySource.String())
	if err != nil || len(owners) != 1 || owners[0] != m.cfg.Single {
		return true, errors.New("standby health source no longer exclusively on standby")
	}
	ok, err := check(ctx, m.cfg.Single, p.StandbySource, p.Endpoint)
	if err != nil || !ok {
		return true, errors.Join(errors.New("independent standby TCP service unavailable"), err)
	}
	if err := verify(ctx, m.cfg); err != nil {
		return true, err
	}
	if ctx.Err() != nil || !m.wiredCarrierDown() {
		return false, ctx.Err()
	}
	log("wired_carrier_down_service_route_withdrawn")
	return true, m.moveVerifiedService(ctx, p.Endpoint, check, label, log, true)
}

// Return to the exact observed address-only primary. An absent route before a
// move must remain absent if the independent post-move service proof fails.
func (m *Manager) rollbackWithdrawnWired() error {
	if err := m.owned(m.cfg.Single); err != nil {
		return err
	}
	if err := m.guardManagedDefaults(); err != nil {
		return err
	}
	safety := m.ops.(HostMoveSafetyOps)
	if err := safety.PreMoveSafe(m.cfg.Single, m.cfg.Address, m.cfg.ServiceHost, m.cfg.Gateway, m.cfg.Metric); err != nil {
		return err
	}
	want := Route{Gateway: m.cfg.Gateway, Device: m.cfg.Single, Metric: m.cfg.Metric}
	if err := m.ops.(WithdrawnHostOps).DeleteHost(m.cfg.ServiceHost, want); err != nil {
		return err
	}
	if state, err := m.route(); err != nil || state.hasManaged {
		return fmt.Errorf("service route changed during rollback: state=%+v error=%v", state, err)
	}
	m.selectRoute("")
	if err := m.ops.DelAddress(m.cfg.Single, m.cfg.Address); err != nil {
		return err
	}
	owners, err := m.ops.AddressOwners(netip.MustParsePrefix(m.cfg.Address).Addr().String())
	if err != nil || len(owners) != 0 {
		return fmt.Errorf("service address ownership changed during rollback: owners=%v error=%v", owners, err)
	}
	if err := m.ops.AddAddress(m.cfg.MLO, m.cfg.Address); err != nil {
		return err
	}
	if exact, err := m.address(m.cfg.MLO); err != nil || !exact {
		return fmt.Errorf("primary service address not restored: %v", err)
	}
	if err := m.checkAddressOwners(); err != nil {
		return err
	}
	m.selectRoute(m.cfg.MLO)
	return nil
}
