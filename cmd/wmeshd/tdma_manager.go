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
	enabled    bool
	interfaces []string
	interval   time.Duration
	planCfg    ptmp.Config

	mu        sync.Mutex
	previous  []ptmp.Sample
	running   bool
	stopped   bool
	applied   bool
	announced bool
	verified  bool
	baseline  map[string]uint16
	nextTry   time.Time
	wg        sync.WaitGroup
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
	curr, ifaces, err := ptmp.Collect("/", m.interfaces)
	if err != nil {
		m.fail(err)
		return
	}
	m.mu.Lock()
	prev := append([]ptmp.Sample(nil), m.previous...)
	m.mu.Unlock()
	plan := ptmp.Plan(prev, curr, m.planCfg)
	m.mu.Lock()
	if m.baseline == nil {
		m.baseline = make(map[string]uint16, len(plan))
	}
	for i := range plan {
		key := plan[i].Interface + "/" + ptmp.FormatMAC(plan[i].MAC)
		if weight, ok := m.baseline[key]; ok {
			plan[i].OldWeight = weight
			plan[i].HaveOldWeight = true
		}
	}
	m.mu.Unlock()
	writes := 0
	if len(plan) > 0 {
		var applyErr error
		writes, applyErr = ptmp.Apply(plan)
		if applyErr != nil {
			m.fail(applyErr)
			m.mu.Lock()
			m.previous = append(m.previous[:0], curr...)
			m.mu.Unlock()
			return
		}
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.previous = append(m.previous[:0], curr...)
	if writes > 0 {
		m.applied = true
		for _, allocation := range plan {
			key := allocation.Interface + "/" + ptmp.FormatMAC(allocation.MAC)
			if _, exists := m.baseline[key]; !exists {
				m.baseline[key] = allocation.OldWeight
			}
		}
	}
	first := !m.announced
	becameVerified := len(plan) > 0 && !m.verified
	if len(plan) > 0 {
		m.verified = true
	}
	m.announced = true
	m.mu.Unlock()
	if becameVerified {
		fmt.Printf("enhanced PTMP scheduler active: interfaces=%d stations=%d enforcement=nl80211-readback\n", len(ifaces), len(plan))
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
	applied := m.applied
	baseline := m.baseline
	names := append([]string(nil), m.interfaces...)
	m.mu.Unlock()
	if applied {
		_ = ptmp.Restore("/", names, baseline)
	}
}
