// Package routefailover moves one dedicated IPv4 backhaul address and its
// default route between an MLO device and a single-link fallback station.
// It is opt-in because many deployments use bridges or platform-owned routing.
package routefailover

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"sync"
)

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)

type Config struct {
	MLO, Single string
	Address     string // host CIDR, e.g. 10.98.98.2/30
	Gateway     string // gateway inside Address's prefix
	Metric      int    // default-route metric; zero selects 100
}

type Route struct {
	Gateway string
	Device  string
	Metric  int
}

type Ops interface {
	// AddressOwners returns every interface with this IPv4 host address,
	// regardless of the prefix length configured on that interface.
	AddressOwners(host string) ([]string, error)
	HasAddress(ifname, cidr string) (bool, error)
	AddAddress(ifname, cidr string) error
	DelAddress(ifname, cidr string) error
	DefaultRoutes() ([]Route, error)
	ReplaceDefault(Route) error
}

type Manager struct {
	cfg      Config
	ops      Ops
	mu       sync.RWMutex // selected is read by the agent status loop
	selected string
	lease    io.Closer
}

type defaultRouteState struct {
	managed           Route
	hasManaged        bool
	externalPreferred bool // a lower-metric default is owned by another uplink
}

func New(cfg Config, ops Ops) (*Manager, error) {
	if !interfaceName.MatchString(cfg.MLO) || !interfaceName.MatchString(cfg.Single) || cfg.MLO == cfg.Single || ops == nil {
		return nil, errors.New("routefailover: distinct MLO and single-link interfaces are required")
	}
	prefix, err := netip.ParsePrefix(cfg.Address)
	if err != nil || !prefix.Addr().Is4() {
		return nil, errors.New("routefailover: address must be an IPv4 CIDR")
	}
	gw, err := netip.ParseAddr(cfg.Gateway)
	if err != nil || !gw.Is4() || !prefix.Contains(gw) || gw == prefix.Addr() {
		return nil, errors.New("routefailover: gateway must be another IPv4 address within the backhaul prefix")
	}
	if cfg.Metric == 0 {
		cfg.Metric = 100
	}
	if cfg.Metric < 1 || cfg.Metric > 65535 {
		return nil, errors.New("routefailover: metric must be between 1 and 65535")
	}
	cfg.Address = prefix.String()
	cfg.Gateway = gw.String()
	return &Manager{cfg: cfg, ops: ops}, nil
}

func (m *Manager) Selected() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.selected
}

func (m *Manager) selectRoute(name string) {
	m.mu.Lock()
	m.selected = name
	m.mu.Unlock()
}

func (m *Manager) Config() Config {
	if m == nil {
		return Config{}
	}
	return m.cfg
}

func (m *Manager) route() (defaultRouteState, error) {
	routes, err := m.ops.DefaultRoutes()
	if err != nil {
		return defaultRouteState{}, err
	}
	var state defaultRouteState
	for _, route := range routes {
		if route.Gateway == m.cfg.Gateway && route.Metric == m.cfg.Metric &&
			(route.Device == m.cfg.MLO || route.Device == m.cfg.Single) {
			if state.hasManaged {
				return defaultRouteState{}, fmt.Errorf("routefailover: multiple managed defaults: %+v", routes)
			}
			state.managed, state.hasManaged = route, true
			continue
		}
		if route.Device == m.cfg.MLO || route.Device == m.cfg.Single ||
			route.Metric >= m.cfg.Metric || state.externalPreferred {
			return defaultRouteState{}, fmt.Errorf("routefailover: ambiguous or competing default routes: %+v", routes)
		}
		state.externalPreferred = true
	}
	return state, nil
}

func (m *Manager) address(ifname string) (bool, error) {
	return m.ops.HasAddress(ifname, m.cfg.Address)
}

// InspectOwner adopts only a complete, exclusive dedicated address and route.
// Empty means no managed state exists yet; a partial or foreign state is an
// error, so a restarted worker never overwrites an uncertain route.
func (m *Manager) InspectOwner() (string, error) {
	if err := m.checkAddressOwners(); err != nil {
		return "", err
	}
	mlo, err := m.address(m.cfg.MLO)
	if err != nil {
		return "", err
	}
	single, err := m.address(m.cfg.Single)
	if err != nil {
		return "", err
	}
	state, err := m.route()
	if err != nil {
		return "", err
	}
	if !mlo && !single && !state.hasManaged && !state.externalPreferred {
		m.selectRoute("")
		return "", nil
	}
	if state.hasManaged && !state.externalPreferred {
		if mlo && !single && state.managed.Device == m.cfg.MLO {
			m.selectRoute(m.cfg.MLO)
			return m.cfg.MLO, nil
		}
		if single && !mlo && state.managed.Device == m.cfg.Single {
			m.selectRoute(m.cfg.Single)
			return m.cfg.Single, nil
		}
	}
	return "", errors.New("routefailover: dedicated address and route have partial or competing ownership")
}

func (m *Manager) checkAddressOwners() error {
	host := netip.MustParsePrefix(m.cfg.Address).Addr().String()
	owners, err := m.ops.AddressOwners(host)
	if err != nil {
		return fmt.Errorf("routefailover: inspect backhaul address owners: %w", err)
	}
	if len(owners) > 1 {
		return fmt.Errorf("routefailover: backhaul address %s has multiple owners: %v", host, owners)
	}
	for _, owner := range owners {
		if owner != m.cfg.MLO && owner != m.cfg.Single {
			return fmt.Errorf("routefailover: backhaul address %s is owned by unconfigured interface %s", host, owner)
		}
		exact, err := m.address(owner)
		if err != nil {
			return fmt.Errorf("routefailover: inspect %s backhaul prefix: %w", owner, err)
		}
		if !exact {
			return fmt.Errorf("routefailover: backhaul address %s has an unexpected prefix on %s", host, owner)
		}
	}
	return nil
}

// Reconcile moves address first, then the default route, only after the caller
// has proved the target station is associated. It refuses unrelated routes and
// verifies each mutation through kernel state before recording the selection.
func (m *Manager) Reconcile(target string) (changed bool, err error) {
	if m == nil {
		return false, nil
	}
	if target != m.cfg.MLO && target != m.cfg.Single {
		return false, errors.New("routefailover: target is not a configured backhaul interface")
	}
	// A previous single-link interface may still own this address after a
	// configuration change. Refuse the entire transition before any mutation.
	if err := m.checkAddressOwners(); err != nil {
		return false, err
	}
	other := m.cfg.MLO
	if target == other {
		other = m.cfg.Single
	}
	targetHas, err := m.address(target)
	if err != nil {
		return false, err
	}
	otherHas, err := m.address(other)
	if err != nil {
		return false, err
	}
	if targetHas && otherHas {
		return false, errors.New("routefailover: address exists on both backhaul interfaces")
	}
	previous, err := m.route()
	if err != nil {
		return false, err
	}
	if targetHas && ((previous.hasManaged && previous.managed.Device == target) ||
		(!previous.hasManaged && previous.externalPreferred)) {
		m.selectRoute(target)
		return false, nil
	}
	if otherHas {
		if err := m.ops.DelAddress(other, m.cfg.Address); err != nil {
			return false, m.rollbackAddress(other, otherHas, target, targetHas,
				fmt.Errorf("remove address from %s: %w", other, err))
		}
		if still, err := m.address(other); err != nil || still {
			return false, fmt.Errorf("routefailover: address still on %s after removal: %v", other, err)
		}
		changed = true
	}
	if !targetHas {
		if err := m.ops.AddAddress(target, m.cfg.Address); err != nil {
			return changed, m.rollbackAddress(other, otherHas, target, targetHas, err)
		}
		if on, err := m.address(target); err != nil || !on {
			return changed, m.rollbackAddress(other, otherHas, target, targetHas,
				fmt.Errorf("address not on %s after add: %v", target, err))
		}
		changed = true
	}
	want := Route{Gateway: m.cfg.Gateway, Device: target, Metric: m.cfg.Metric}
	// If a lower-metric Ethernet route is the only default, the platform owns
	// routing. Move the backhaul address without installing another default.
	// If Ethernet later disappears, the next tick can install the managed route.
	if !previous.externalPreferred || previous.hasManaged {
		if !previous.hasManaged || previous.managed != want {
			if err := m.ops.ReplaceDefault(want); err != nil {
				return changed, m.rollbackRoute(other, otherHas, target, targetHas, previous, err)
			}
			got, err := m.route()
			if err != nil || !got.hasManaged || got.managed != want {
				return changed, m.rollbackRoute(other, otherHas, target, targetHas, previous,
					fmt.Errorf("default route did not move to %s: state=%+v err=%v", target, got, err))
			}
			changed = true
		}
	}
	m.selectRoute(target)
	return changed, nil
}

func (m *Manager) rollbackAddress(old string, oldHad bool, attempted string, attemptedHad bool, cause error) error {
	// An add can take effect even if it reports an error. Remove that address
	// before restoring the old one so duplicate ownership is never intentional.
	// An address that already existed on the target is not ours to remove.
	if on, err := m.address(attempted); err != nil {
		return fmt.Errorf("routefailover: %v; rollback inspect: %w", cause, err)
	} else if on && !attemptedHad {
		if err := m.ops.DelAddress(attempted, m.cfg.Address); err != nil {
			return fmt.Errorf("routefailover: %v; rollback remove attempted address: %w", cause, err)
		}
		if still, err := m.address(attempted); err != nil || still {
			return fmt.Errorf("routefailover: %v; rollback refused because address remains on %s: %v", cause, attempted, err)
		}
	}
	if oldHad {
		if on, err := m.address(old); err != nil {
			return fmt.Errorf("routefailover: %v; rollback inspect old address: %w", cause, err)
		} else if !on {
			if err := m.ops.AddAddress(old, m.cfg.Address); err != nil {
				return fmt.Errorf("routefailover: %v; rollback restore address: %w", cause, err)
			}
		}
		if on, err := m.address(old); err != nil || !on {
			return fmt.Errorf("routefailover: %v; rollback address did not return to %s: %v", cause, old, err)
		}
		m.selectRoute(old)
	} else {
		m.selectRoute("")
	}
	return fmt.Errorf("routefailover: %w", cause)
}

func (m *Manager) rollbackRoute(old string, oldHad bool, attempted string, attemptedHad bool, previous defaultRouteState, cause error) error {
	// Keep the new address if the route already points at it despite an error;
	// this leaves one usable path and avoids restoring the same IP twice.
	got, err := m.route()
	if err != nil {
		m.selectRoute("")
		return fmt.Errorf("routefailover: %v; route state is uncertain, leaving target address in place: %w", cause, err)
	}
	if got.hasManaged && got.managed.Device == attempted {
		m.selectRoute(attempted)
		return fmt.Errorf("routefailover: %v; route already moved to %s", cause, attempted)
	}
	rollbackErr := m.rollbackAddress(old, oldHad, attempted, attemptedHad, cause)
	oldOn, oldErr := m.address(old)
	newOn, newErr := m.address(attempted)
	if oldErr != nil || newErr != nil {
		return fmt.Errorf("%v; rollback inspect old=%v new=%v", rollbackErr, oldErr, newErr)
	}
	if previous.hasManaged && oldOn && !newOn && previous.managed.Device != attempted {
		got, err := m.route()
		if err != nil || !got.hasManaged || got.managed != previous.managed {
			if err := m.ops.ReplaceDefault(previous.managed); err != nil {
				return fmt.Errorf("%v; restore default route: %w", rollbackErr, err)
			}
			got, err = m.route()
			if err != nil || !got.hasManaged || got.managed != previous.managed {
				return fmt.Errorf("%v; default route not restored: state=%+v err=%v", rollbackErr, got, err)
			}
		}
	}
	return rollbackErr
}
