// Package uplink selects one forwarding port for an agent LAN bridge. The
// caller supplies a dedicated wired uplink and an already associated 4-address
// wireless station. Only one of those ports may belong to the bridge at once.
package uplink

import (
	"errors"
	"fmt"
	"strings"
)

const restoreSamples = 4 // four 500 ms agent ticks before preferring wired again
const failSamples = 2    // two failed health samples before leaving a carrier-up wired port

// Config names the bridge and the two exclusive upstream ports.
type Config struct {
	Bridge string
	Wired  string
	Mesh   string
	// WiredHealthTarget is an IPv4 address on the bridge LAN, or "auto" to
	// discover its default gateway. Empty retains carrier-only behavior.
	WiredHealthTarget string
}

// WiredHealthProbe checks the wired port itself, including while detached
// from the bridge. A routed probe through the selected uplink is unsuitable.
type WiredHealthProbe interface {
	WiredReachable(bridge, wired, target string) (bool, error)
}

// Ops isolates Linux bridge and carrier operations for deterministic policy
// tests. Master returns an empty string when an interface is absent or free.
type Ops interface {
	Carrier(ifname string) (bool, error)
	Master(ifname string) (string, error)
	Add(bridge, ifname string) error
	Del(bridge, ifname string) error
	// OwnAddressConflict must fail closed when the duplicate-address probe
	// cannot run. Every mesh handoff needs this check before bridge mutation.
	OwnAddressConflict(bridge, mesh string) (bool, error)
}

// Manager keeps wired and wireless forwarding mutually exclusive. Reconcile
// is intended for the agent's single-threaded 500 ms tick.
type Manager struct {
	cfg         Config
	ops         Ops
	wiredStable int
	wiredFailed int
	initialized bool
	selected    string
}

func validName(name string) bool {
	return name != "" && len(name) < 16 && !strings.ContainsAny(name, "/\x00\n\r\t ")
}

func New(cfg Config, ops Ops) (*Manager, error) {
	if !validName(cfg.Bridge) || !validName(cfg.Wired) || !validName(cfg.Mesh) ||
		cfg.Bridge == cfg.Wired || cfg.Bridge == cfg.Mesh || cfg.Wired == cfg.Mesh || ops == nil {
		return nil, errors.New("uplink: bridge, wired and mesh must be distinct interface names")
	}
	if cfg.WiredHealthTarget != "" {
		if _, ok := ops.(WiredHealthProbe); !ok {
			return nil, errors.New("uplink: wired health probe unavailable")
		}
	}
	return &Manager{cfg: cfg, ops: ops}, nil
}

// Reconcile selects wired while its carrier and optional target are healthy.
// Carrier loss is immediate; target failure needs two consecutive samples.
// Wired restoration waits for four consecutive healthy samples. It detaches
// the old port before attaching the new one to avoid a bridge loop.
func (m *Manager) Reconcile(meshReady bool) (selected string, changed bool, err error) {
	return m.reconcile(meshReady, false)
}

// CarrierLoss checks a kernel notification against the live wired port. A
// carrier-up read is ignored; only scheduled samples advance health debounce.
func (m *Manager) CarrierLoss(meshReady bool) (string, bool, error) {
	return m.reconcile(meshReady, true)
}

func (m *Manager) reconcile(meshReady, lossOnly bool) (selected string, changed bool, err error) {
	if m == nil {
		return "", false, nil
	}
	wiredUp, err := m.ops.Carrier(m.cfg.Wired)
	if err != nil {
		return m.selected, false, fmt.Errorf("uplink: wired carrier: %w", err)
	}
	if lossOnly && wiredUp {
		return m.selected, false, nil
	}
	wiredMaster, err := m.ops.Master(m.cfg.Wired)
	if err != nil {
		return m.selected, false, fmt.Errorf("uplink: wired master: %w", err)
	}
	meshMaster, err := m.ops.Master(m.cfg.Mesh)
	if err != nil {
		return m.selected, false, fmt.Errorf("uplink: mesh master: %w", err)
	}
	for _, master := range []string{wiredMaster, meshMaster} {
		if master != "" && master != m.cfg.Bridge {
			return m.selected, false, fmt.Errorf("uplink: configured port belongs to another bridge %q", master)
		}
	}
	m.initialized = true
	wiredHealthy := wiredUp
	if wiredUp && m.cfg.WiredHealthTarget != "" {
		probe := m.ops.(WiredHealthProbe)
		wiredHealthy, err = probe.WiredReachable(m.cfg.Bridge, m.cfg.Wired, m.cfg.WiredHealthTarget)
		if err != nil {
			// Carrier can fall between the first check and the ARP send.
			// A fresh down reading permits immediate failover in this tick.
			stillUp, carrierErr := m.ops.Carrier(m.cfg.Wired)
			if carrierErr != nil || stillUp {
				m.wiredFailed = 0
				m.wiredStable = 0
				return m.selected, false, fmt.Errorf("uplink: wired health probe: %w", err)
			}
			wiredUp, wiredHealthy = false, false
		}
	}
	if wiredHealthy {
		m.wiredFailed = 0
		if m.wiredStable < restoreSamples {
			m.wiredStable++
		}
	} else {
		m.wiredStable = 0
		if m.wiredFailed < failSamples {
			m.wiredFailed++
		}
	}
	// Carrier loss remains immediate. A carrier-up health failure is debounced
	// only while wired is forwarding; an already selected mesh stays selected.
	wiredUsable := wiredUp && (wiredHealthy || m.wiredFailed < failSamples)
	desired := m.cfg.Wired
	if !wiredUsable && (meshReady || meshMaster == m.cfg.Bridge) {
		desired = m.cfg.Mesh
	} else if wiredUp && meshMaster == m.cfg.Bridge && m.wiredStable < restoreSamples {
		desired = m.cfg.Mesh
	}
	old := ""
	if wiredMaster == m.cfg.Bridge {
		old = m.cfg.Wired
	}
	if meshMaster == m.cfg.Bridge {
		old = m.cfg.Mesh
	}
	if desired == m.cfg.Wired {
		if meshMaster == m.cfg.Bridge {
			if err := m.ops.Del(m.cfg.Bridge, m.cfg.Mesh); err != nil {
				return m.selected, false, fmt.Errorf("uplink: detach mesh: %w", err)
			}
			if err := m.verifyDetached(m.cfg.Mesh); err != nil {
				return m.selected, false, err
			}
			changed = true
		}
		if wiredMaster != m.cfg.Bridge {
			attachErr := m.ops.Add(m.cfg.Bridge, m.cfg.Wired)
			if attachErr == nil {
				attachErr = m.verifyAttached(m.cfg.Wired)
			}
			if attachErr != nil {
				if rollbackErr := m.rollback(old, m.cfg.Wired); rollbackErr != nil {
					return m.selected, changed, fmt.Errorf("uplink: attach wired: %v; %w", attachErr, rollbackErr)
				}
				return m.selected, changed, fmt.Errorf("uplink: attach wired: %w", attachErr)
			}
			changed = true
		}
	} else {
		if meshMaster != m.cfg.Bridge {
			conflict, probeErr := m.ops.OwnAddressConflict(m.cfg.Bridge, m.cfg.Mesh)
			if probeErr != nil {
				return m.selected, false, fmt.Errorf("uplink: mesh address preflight: %w", probeErr)
			}
			if conflict {
				return m.selected, false, errors.New("uplink: mesh address preflight found duplicate bridge IPv4 address")
			}
		}
		if wiredMaster == m.cfg.Bridge {
			if err := m.ops.Del(m.cfg.Bridge, m.cfg.Wired); err != nil {
				return m.selected, false, fmt.Errorf("uplink: detach wired: %w", err)
			}
			if err := m.verifyDetached(m.cfg.Wired); err != nil {
				return m.selected, false, err
			}
			changed = true
		}
		if meshMaster != m.cfg.Bridge {
			attachErr := m.ops.Add(m.cfg.Bridge, m.cfg.Mesh)
			if attachErr == nil {
				attachErr = m.verifyAttached(m.cfg.Mesh)
			}
			if attachErr != nil {
				if rollbackErr := m.rollback(old, m.cfg.Mesh); rollbackErr != nil {
					return m.selected, changed, fmt.Errorf("uplink: attach mesh: %v; %w", attachErr, rollbackErr)
				}
				return m.selected, changed, fmt.Errorf("uplink: attach mesh: %w", attachErr)
			}
			changed = true
		}
	}
	m.selected = desired
	return desired, changed, nil
}

// A successful bridge ioctl alone is insufficient evidence that the old port
// stopped forwarding. Check the kernel state before attaching the other port.
func (m *Manager) verifyDetached(ifname string) error {
	master, err := m.ops.Master(ifname)
	if err != nil {
		return fmt.Errorf("uplink: verify %s detached: %w", ifname, err)
	}
	if master != "" {
		return fmt.Errorf("uplink: %s still belongs to bridge %q after detach", ifname, master)
	}
	return nil
}

func (m *Manager) verifyAttached(ifname string) error {
	master, err := m.ops.Master(ifname)
	if err != nil {
		return fmt.Errorf("uplink: verify %s attached: %w", ifname, err)
	}
	if master != m.cfg.Bridge {
		return fmt.Errorf("uplink: %s belongs to bridge %q after attach; expected %q", ifname, master, m.cfg.Bridge)
	}
	return nil
}

func (m *Manager) rollback(old, attempted string) error {
	// An ioctl can report an error after the kernel has applied a change.
	// Reattaching the old path in that case would create a forwarding loop.
	master, err := m.ops.Master(attempted)
	if err != nil {
		return fmt.Errorf("uplink: rollback cannot inspect %s: %w", attempted, err)
	}
	if master != "" {
		if master == m.cfg.Bridge {
			m.selected = attempted
		}
		return fmt.Errorf("uplink: rollback refused; %s still belongs to bridge %q", attempted, master)
	}
	if old == "" {
		m.selected = ""
		return nil
	}
	if err := m.ops.Add(m.cfg.Bridge, old); err != nil {
		m.selected = ""
		return fmt.Errorf("uplink: rollback attach %s: %w", old, err)
	}
	if err := m.verifyAttached(old); err != nil {
		m.selected = ""
		return err
	}
	m.selected = old
	return nil
}

// Restore returns to wired on stop only with sufficient wired evidence. If
// wired is down or its optional health probe is unstable, it leaves the mesh
// path in place so a daemon restart does not cut the working uplink.
func (m *Manager) Restore() error {
	if m == nil || !m.initialized {
		return nil
	}
	meshMaster, err := m.ops.Master(m.cfg.Mesh)
	if err != nil {
		return err
	}
	if meshMaster != "" && meshMaster != m.cfg.Bridge {
		return fmt.Errorf("uplink: restore mesh belongs to another bridge %q", meshMaster)
	}
	wiredMaster, err := m.ops.Master(m.cfg.Wired)
	if err != nil {
		return err
	}
	if wiredMaster != "" && wiredMaster != m.cfg.Bridge {
		return fmt.Errorf("uplink: restore wired belongs to another bridge %q", wiredMaster)
	}
	wiredUp, err := m.ops.Carrier(m.cfg.Wired)
	if err != nil {
		return fmt.Errorf("uplink: restore carrier: %w", err)
	}
	if !wiredUp && meshMaster == m.cfg.Bridge {
		m.selected = m.cfg.Mesh
		return nil
	}
	if wiredUp && meshMaster == m.cfg.Bridge && m.cfg.WiredHealthTarget != "" {
		if m.wiredStable < restoreSamples {
			m.selected = m.cfg.Mesh
			return nil
		}
		probe := m.ops.(WiredHealthProbe)
		healthy, probeErr := probe.WiredReachable(m.cfg.Bridge, m.cfg.Wired, m.cfg.WiredHealthTarget)
		if probeErr != nil || !healthy {
			m.selected = m.cfg.Mesh
			return nil
		}
	}
	if meshMaster == m.cfg.Bridge {
		if err := m.ops.Del(m.cfg.Bridge, m.cfg.Mesh); err != nil {
			return fmt.Errorf("uplink: restore detach mesh: %w", err)
		}
		if err := m.verifyDetached(m.cfg.Mesh); err != nil {
			return err
		}
	}
	if wiredMaster == "" {
		attachErr := m.ops.Add(m.cfg.Bridge, m.cfg.Wired)
		if attachErr == nil {
			attachErr = m.verifyAttached(m.cfg.Wired)
		}
		if attachErr != nil {
			old := ""
			if meshMaster == m.cfg.Bridge {
				old = m.cfg.Mesh
			}
			if rollbackErr := m.rollback(old, m.cfg.Wired); rollbackErr != nil {
				return fmt.Errorf("uplink: restore attach wired: %v; %w", attachErr, rollbackErr)
			}
			return fmt.Errorf("uplink: restore attach wired: %w", attachErr)
		}
	}
	m.selected = m.cfg.Wired
	return nil
}

func (m *Manager) Selected() string {
	if m == nil {
		return ""
	}
	return m.selected
}

func (m *Manager) Config() Config {
	if m == nil {
		return Config{}
	}
	return m.cfg
}
