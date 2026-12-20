//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"wantasticmesh/internal/ptmp"
)

// tdmaManager runs the adaptive PTMP airtime policy. Precise transmission
// timing remains in the kernel/firmware scheduler; this manager measures,
// computes, applies, verifies and rolls back relative station weights.
type tdmaManager struct {
	enabled      bool
	applyEnabled bool
	interfaces   []string
	interval     time.Duration
	planCfg      ptmp.Config

	mu        sync.Mutex
	previous  []ptmp.Sample
	running   bool
	stopped   bool
	announced bool
	verified  bool
	owned     map[tdmaReceipt]ptmp.Allocation
	collect   func(string, []string) ([]ptmp.Sample, []ptmp.Interface, error)
	apply     func([]ptmp.Allocation) ([]ptmp.Allocation, error)
	restore   func([]ptmp.Allocation) error
	nextTry   time.Time
	wg        sync.WaitGroup
}

type tdmaStation struct {
	iface string
	index int
	mac   [6]byte
}

type tdmaReceipt struct {
	station tdmaStation
	weight  uint16
}

func envEnabled(name string) bool {
	v := strings.TrimSpace(os.Getenv(name))
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "on")
}

func envUint16(name string, fallback uint16) (uint16, error) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("%s must be an integer in 1..65535", name)
	}
	return uint16(n), nil
}

func splitInterfaces(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

func newTDMAManagerFromEnv() (*tdmaManager, error) {
	m := &tdmaManager{interval: 2 * time.Second}
	if !envEnabled("WMESH_TDMA_ENABLE") {
		return m, nil
	}
	base, err := envUint16("WMESH_TDMA_BASE_WEIGHT", 256)
	if err != nil {
		return nil, err
	}
	minWeight, err := envUint16("WMESH_TDMA_MIN_WEIGHT", 64)
	if err != nil {
		return nil, err
	}
	maxWeight, err := envUint16("WMESH_TDMA_MAX_WEIGHT", 1024)
	if err != nil {
		return nil, err
	}
	if minWeight > base || base > maxWeight {
		return nil, errors.New("TDMA weights must satisfy min <= base <= max")
	}
	if text := strings.TrimSpace(os.Getenv("WMESH_TDMA_INTERVAL_MS")); text != "" {
		ms, parseErr := strconv.Atoi(text)
		if parseErr != nil || ms < 1000 || ms > 60000 {
			return nil, errors.New("WMESH_TDMA_INTERVAL_MS must be 1000..60000")
		}
		m.interval = time.Duration(ms) * time.Millisecond
	}
	m.enabled = true
	m.applyEnabled = envEnabled("WMESH_TDMA_APPLY_EXPERIMENTAL")
	m.collect, m.apply, m.restore = ptmp.Collect, ptmp.ApplyTracked, ptmp.RestoreOwned
	m.owned = make(map[tdmaReceipt]ptmp.Allocation)
	m.interfaces = splitInterfaces(os.Getenv("WMESH_TDMA_INTERFACES"))
	m.planCfg = ptmp.Config{BaseWeight: base, MinWeight: minWeight, MaxWeight: maxWeight,
		IdleAfterMs: 5000, HysteresisPct: 8, MaxStepPct: 25}
	return m, nil
}

func (m *tdmaManager) wanted() bool { return m != nil && m.enabled }

func (m *tdmaManager) reconcile(now time.Time) {
	if !m.wanted() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.running || now.Before(m.nextTry) {
		return
	}
	m.running = true
	m.nextTry = now.Add(m.interval)
	m.wg.Add(1)
	go m.work()
}

func (m *tdmaManager) work() {
	defer m.wg.Done()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()
	curr, ifaces, err := m.collect("/", m.interfaces)
	if err != nil {
		m.fail(err)
		return
	}
	m.mu.Lock()
	prev := append([]ptmp.Sample(nil), m.previous...)
	m.mu.Unlock()
	plan := ptmp.Plan(prev, curr, m.planCfg)
	// One worker runs at a time. Keep only ownership confirmed by the
	// complete collection, including the last weight we actually wrote.
	live := make(map[tdmaStation]ptmp.Sample, len(curr))
	for _, s := range curr {
		live[tdmaStation{s.Interface, s.IfIndex, s.MAC}] = s
	}
	for key := range m.owned {
		s, exists := live[key.station]
		if !exists || (s.HaveWeight && s.CurrentWeight != 0 && s.CurrentWeight != key.weight) {
			delete(m.owned, key)
		}
	}
	m.mu.Lock()
	stopped := m.stopped
	m.mu.Unlock()
	if stopped {
		return
	}
	var changed []ptmp.Allocation
	if m.applyEnabled && len(plan) > 0 {
		changed, err = m.apply(plan)
	}
	// close waits for this worker. Account for an in-flight write even if
	// shutdown began while the driver was applying it.
	for _, a := range changed {
		station := tdmaStation{a.Interface, a.IfIndex, a.MAC}
		previous := tdmaReceipt{station, a.OldWeight}
		if old, ok := m.owned[previous]; ok {
			a.OldWeight = old.OldWeight
			// A failed epoch with unreadable rollback can have left either
			// the previous value or the attempted value in the driver.
			if err == nil {
				delete(m.owned, previous)
			}
		}
		if a.Weight != a.OldWeight {
			m.owned[tdmaReceipt{station, a.Weight}] = a
		}
	}
	m.mu.Lock()
	m.previous = append(m.previous[:0], curr...)
	if err != nil || m.stopped {
		m.mu.Unlock()
		if err != nil {
			m.fail(err)
		}
		return
	}
	first := !m.announced
	becameVerified := m.applyEnabled && len(changed) > 0 && !m.verified
	if becameVerified {
		m.verified = true
	}
	m.announced = true
	m.mu.Unlock()
	if becameVerified {
		fmt.Printf("enhanced PTMP scheduler active: interfaces=%d stations=%d enforcement=nl80211-readback\n", len(ifaces), len(plan))
	} else if first && !m.applyEnabled {
		fmt.Printf("PTMP scheduler planning only: interfaces=%d; weight writes require WMESH_TDMA_APPLY_EXPERIMENTAL=1\n", len(ifaces))
	} else if first {
		fmt.Printf("enhanced PTMP scheduler armed: interfaces=%d; waiting for an associated station to verify enforcement\n", len(ifaces))
	}
}

func (m *tdmaManager) fail(err error) {
	fmt.Fprintln(os.Stderr, "enhanced PTMP scheduler:", err)
	m.mu.Lock()
	// Unsupported firmware must not be hammered every daemon tick.
	m.nextTry = time.Now().Add(30 * time.Second)
	m.mu.Unlock()
}

func (m *tdmaManager) close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopped = true
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	var changes []ptmp.Allocation
	for _, a := range m.owned {
		changes = append(changes, a)
	}
	clear(m.owned)
	m.mu.Unlock()
	if len(changes) > 0 {
		if err := m.restore(changes); err != nil {
			fmt.Fprintln(os.Stderr, "PTMP shutdown:", err)
		}
	}
}
