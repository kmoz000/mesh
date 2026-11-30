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
	MLO, Single  string
	Address      string // host CIDR, e.g. 10.98.98.2/30
	Gateway      string // gateway inside Address's prefix
	Metric       int    // default-route metric; zero selects 100
	ServiceHost  string // optional exact IPv4 service destination; empty uses default route
	WiredPrimary bool   // service worker with an independently pinned Ethernet primary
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

// HostRouteOps is required only for destination-scoped service routing.
// Keeping it separate preserves the legacy Ops contract.
type HostRouteOps interface {
	HostRoutes(host string) ([]Route, error)
	ReplaceHost(host string, route Route) error
}

// HostMoveSafetyOps refuses to remove the last address from an interface
// carrying routes outside the dedicated service path and kernel prefix.
type HostMoveSafetyOps interface {
	PreMoveSafe(ifname, cidr, host, gateway string, metric int) error
}

// WithdrawnHostOps restores only a previously absent, exact /32. AddHost
// uses an exclusive kernel add, never a replacement.
type WithdrawnHostOps interface {
	AddHost(host string, route Route) error
	DeleteHost(host string, route Route) error
}

// IndependentDefaultOps separately proves an observed standby default can
// survive moving the service address off the standby.
type IndependentDefaultOps interface {
	VerifyStandbyDefault(route Route, cfg Config) error
}

type AllDefaultRouteOps interface {
	AllDefaultRoutes() ([]Route, error)
}

type Manager struct {
	// Installed before starting the service worker. A nil hook is inert.
	postMove func(string, netip.Addr, netip.AddrPort) func()

	cfg       Config
	ops       Ops
	hostOps   HostRouteOps
	mu        sync.RWMutex // selected is read by the agent status loop
	selected  string
	lease     io.Closer
	wiredLoss chan struct{}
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
	var hostOps HostRouteOps
	if cfg.ServiceHost != "" {
		host, err := netip.ParseAddr(cfg.ServiceHost)
		if err != nil || !host.Is4() || !host.IsGlobalUnicast() || host == prefix.Addr() {
			return nil, errors.New("routefailover: service host must be a distinct unicast IPv4 address")
		}
		var ok bool
		hostOps, ok = ops.(HostRouteOps)
		if !ok {
			return nil, errors.New("routefailover: service host requires host-route operations")
		}
		cfg.ServiceHost = host.String()
	}
	m := &Manager{cfg: cfg, ops: ops, hostOps: hostOps}
	if cfg.WiredPrimary && cfg.ServiceHost != "" {
		m.wiredLoss = make(chan struct{}, 1)
	}
	return m, nil
}

// NotifyWiredLoss coalesces kernel notifications for the dedicated wired service.
// The route worker independently verifies the current device and service state.
func (m *Manager) NotifyWiredLoss() {
	select {
	case m.wiredLoss <- struct{}{}:
	default:
	}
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
	if m.hostOps != nil {
		routes, err := m.hostOps.HostRoutes(m.cfg.ServiceHost)
		if err != nil {
			return defaultRouteState{}, err
		}
		if len(routes) == 0 {
			return defaultRouteState{}, nil
		}
		if len(routes) != 1 || routes[0].Gateway != m.cfg.Gateway || routes[0].Metric != m.cfg.Metric ||
			(routes[0].Device != m.cfg.MLO && routes[0].Device != m.cfg.Single) {
			return defaultRouteState{}, fmt.Errorf("routefailover: foreign or ambiguous service host route: %+v", routes)
		}
		return defaultRouteState{managed: routes[0], hasManaged: true}, nil
	}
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

// A last-address deletion can cause Linux to discard a route on that device.
// Only the wired-service standby may carry a default, and only with positive
// evidence that its gateway and source survive the dedicated address move.
func (m *Manager) guardManagedDefaults() error {
	if m.hostOps == nil {
		return nil
	}
	var routes []Route
	var err error
	if all, ok := m.ops.(AllDefaultRouteOps); ok {
		routes, err = all.AllDefaultRoutes()
	} else {
		routes, err = m.ops.DefaultRoutes()
	}
	if err != nil {
		return err
	}
	for _, route := range routes {
		if m.cfg.WiredPrimary && route.Device == m.cfg.Single {
			if safe, ok := m.ops.(IndependentDefaultOps); ok {
				if err := safe.VerifyStandbyDefault(route, m.cfg); err != nil {
					return err
				}
				continue
			}
		}
		if route.Device == m.cfg.MLO || route.Device == m.cfg.Single {
			return fmt.Errorf("routefailover: default route on managed interface %s blocks service host move", route.Device)
		}
	}
	return nil
}

func (m *Manager) replaceRoute(route Route) error {
	if m.hostOps != nil {
		return m.hostOps.ReplaceHost(m.cfg.ServiceHost, route)
	}
	return m.ops.ReplaceDefault(route)
}

func (m *Manager) address(ifname string) (bool, error) {
	return m.ops.HasAddress(ifname, m.cfg.Address)
}

// InspectOwner adopts only a complete, exclusive dedicated address and route.
// Empty means no managed state exists yet; a partial or foreign state is an
// error, so a restarted worker never overwrites an uncertain route.
func (m *Manager) InspectOwner() (string, error) {
	if err := m.guardManagedDefaults(); err != nil {
		return "", err
	}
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
	return "", errPartialOwnership
}

var errLostHostOwnership = errors.New("service host route ownership lost")

var errPartialOwnership = errors.New("routefailover: dedicated address and route have partial or competing ownership")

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
	return m.reconcile(target, false)
}

func (m *Manager) reconcile(target string, withdrawnPrimary bool) (changed bool, err error) {
	if m == nil {
		return false, nil
	}
	if target != m.cfg.MLO && target != m.cfg.Single {
		return false, errors.New("routefailover: target is not a configured backhaul interface")
	}
	if err := m.guardManagedDefaults(); err != nil {
		return false, err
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
	exclusive, canAdd := m.ops.(WithdrawnHostOps)
	if withdrawnPrimary && (!canAdd || !m.cfg.WiredPrimary || m.hostOps == nil || other != m.cfg.MLO ||
		!otherHas || targetHas || previous.hasManaged || previous.externalPreferred || m.Selected() != other) {
		return false, errors.New("routefailover: withdrawn wired service changed before move")
	}
	if targetHas && ((previous.hasManaged && previous.managed.Device == target) ||
		(!previous.hasManaged && previous.externalPreferred)) {
		m.selectRoute(target)
		return false, nil
	}
	if otherHas {
		if m.hostOps != nil {
			safety, ok := m.ops.(HostMoveSafetyOps)
			if !ok {
				return false, errors.New("routefailover: service host move requires route safety inspection")
			}
			if err := safety.PreMoveSafe(other, m.cfg.Address, m.cfg.ServiceHost, m.cfg.Gateway, m.cfg.Metric); err != nil {
				return false, err
			}
		}
		if err := m.ops.DelAddress(other, m.cfg.Address); err != nil {
			return false, m.rollbackAddressAndHostRoute(other, otherHas, target, targetHas, previous,
				fmt.Errorf("remove address from %s: %w", other, err))
		}
		if still, err := m.address(other); err != nil || still {
			return false, m.rollbackAddressAndHostRoute(other, otherHas, target, targetHas, previous,
				fmt.Errorf("routefailover: address still on %s after removal: %v", other, err))
		}
		changed = true
	}
	if !targetHas {
		if err := m.ops.AddAddress(target, m.cfg.Address); err != nil {
			return changed, m.rollbackAddressAndHostRoute(other, otherHas, target, targetHas, previous, err)
		}
		if on, err := m.address(target); err != nil || !on {
			return changed, m.rollbackAddressAndHostRoute(other, otherHas, target, targetHas, previous,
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
			if withdrawnPrimary {
				if err := exclusive.AddHost(m.cfg.ServiceHost, want); err != nil {
					// An independent writer may have won. Do not adopt its route
					// or remove an address on which that route could depend.
					if got, inspectErr := m.route(); inspectErr != nil || got.hasManaged {
						m.selectRoute("")
						return changed, fmt.Errorf("%w: exclusive add refused and route ownership changed: %v", errLostHostOwnership, err)
					}
					return changed, m.rollbackAddress(other, otherHas, target, targetHas, err)
				}
			} else if err := m.replaceRoute(want); err != nil {
				return changed, m.rollbackRoute(other, otherHas, target, targetHas, previous, err)
			}
			got, err := m.route()
			if err != nil || !got.hasManaged || got.managed != want {
				if withdrawnPrimary {
					m.selectRoute("")
					return changed, fmt.Errorf("%w: exclusive added route uncertain: state=%+v error=%v", errLostHostOwnership, got, err)
				}
				return changed, m.rollbackRoute(other, otherHas, target, targetHas, previous,
					fmt.Errorf("default route did not move to %s: state=%+v err=%v", target, got, err))
			}
			changed = true
		}
	}
	m.selectRoute(target)
	return changed, nil
}

func (m *Manager) rollbackAddressAndHostRoute(old string, oldHad bool, attempted string, attemptedHad bool, previous defaultRouteState, cause error) error {
	rollbackErr := m.rollbackAddress(old, oldHad, attempted, attemptedHad, cause)
	if m.hostOps == nil || !previous.hasManaged || !oldHad {
		return rollbackErr
	}
	got, err := m.route()
	if err != nil {
		m.selectRoute("")
		return fmt.Errorf("%v; service route rollback uncertain: %w", rollbackErr, err)
	}
	if got.hasManaged && got.managed == previous.managed {
		return rollbackErr
	}
	if got.hasManaged {
		m.selectRoute("")
		return fmt.Errorf("%v; service route changed during rollback", rollbackErr)
	}
	if on, err := m.address(old); err != nil || !on {
		m.selectRoute("")
		return fmt.Errorf("%v; cannot restore service route without old address: %v", rollbackErr, err)
	}
	if err := m.replaceRoute(previous.managed); err != nil {
		m.selectRoute("")
		return fmt.Errorf("%v; restore service route: %w", rollbackErr, err)
	}
	got, err = m.route()
	if err != nil || !got.hasManaged || got.managed != previous.managed {
		m.selectRoute("")
		return fmt.Errorf("%v; service route not restored: state=%+v err=%v", rollbackErr, got, err)
	}
	return rollbackErr
}

func (m *Manager) rollbackAddress(old string, oldHad bool, attempted string, attemptedHad bool, cause error) error {
	// An add can take effect even if it reports an error. Remove that address
	// before restoring the old one so duplicate ownership is never intentional.
	// An address that already existed on the target is not ours to remove.
	if on, err := m.address(attempted); err != nil {
		return fmt.Errorf("routefailover: %v; rollback inspect: %w", cause, err)
	} else if on && !attemptedHad {
		if m.hostOps != nil {
			safe, ok := m.ops.(HostMoveSafetyOps)
			if !ok {
				return fmt.Errorf("%w: cannot prove attempted address safe to remove", errLostHostOwnership)
			}
			if err := safe.PreMoveSafe(attempted, m.cfg.Address, m.cfg.ServiceHost, m.cfg.Gateway, m.cfg.Metric); err != nil {
				m.selectRoute("")
				return fmt.Errorf("%w: %v; rollback address dependencies changed: %v", errLostHostOwnership, cause, err)
			}
		}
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
			if err := m.replaceRoute(previous.managed); err != nil {
				m.selectRoute("")
				return fmt.Errorf("%v; restore default route: %w", rollbackErr, err)
			}
			got, err = m.route()
			if err != nil || !got.hasManaged || got.managed != previous.managed {
				m.selectRoute("")
				return fmt.Errorf("%v; default route not restored: state=%+v err=%v", rollbackErr, got, err)
			}
		}
	}
	return rollbackErr
}
