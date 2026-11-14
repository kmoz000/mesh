//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"wantasticmesh/internal/meshpoint"
	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/wmproto"
)

// meshManager keeps a secure 802.11s mesh point alive on either daemon role.
// Setting WMESH_11S_ID enables it; every node derives the same SAE credential
// from the network master key while transport credentials stay separate.
type meshManager struct {
	cfg      meshpoint.Config
	interval time.Duration

	mu      sync.Mutex
	group   *meshpoint.Group
	forming bool
	stopped bool
	lastTry time.Time
	wg      sync.WaitGroup
}

func newMeshManagerFromEnv(master []byte) (*meshManager, error) {
	m := &meshManager{interval: 15 * time.Second}
	meshID := os.Getenv("WMESH_11S_ID")
	if meshID == "" {
		return m, nil
	}
	radioDev := os.Getenv("WMESH_11S_RADIO")
	if radioDev == "" {
		return nil, errors.New("WMESH_11S_ID set but WMESH_11S_RADIO is empty")
	}
	phy, err := meshpoint.PhyIndexOf(radioDev)
	if err != nil {
		return nil, fmt.Errorf("802.11s radio %q: %w", radioDev, err)
	}
	freq, err := strconv.Atoi(os.Getenv("WMESH_11S_FREQ"))
	if err != nil || freq <= 0 {
		return nil, errors.New("WMESH_11S_FREQ must be a positive MHz frequency")
	}
	psk, err := wmproto.MeshPSK(master)
	if err != nil {
		return nil, fmt.Errorf("derive 802.11s key: %w", err)
	}
	ifname := os.Getenv("WMESH_11S_IF")
	if ifname == "" {
		ifname = "wmesh0"
	}
	m.cfg = meshpoint.Config{
		Phy: phy, IfName: ifname, MeshID: meshID, SAEPassword: psk,
		FrequencyMHz: freq, Forwarding: os.Getenv("WMESH_11S_FORWARDING") != "0",
		Bridge: os.Getenv("WMESH_11S_BRIDGE"),
	}
	return m, nil
}

func (m *meshManager) wanted() bool { return m != nil && m.cfg.MeshID != "" }

func (m *meshManager) reconcile(now time.Time) {
	if !m.wanted() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.forming || now.Sub(m.lastTry) < m.interval {
		return
	}
	m.forming = true
	m.lastTry = now
	m.wg.Add(1)
	go m.work()
}

func (m *meshManager) work() {
	defer m.wg.Done()
	defer func() {
		m.mu.Lock()
		m.forming = false
		m.mu.Unlock()
	}()
	m.mu.Lock()
	group := m.group
	m.mu.Unlock()
	if group != nil {
		if active, _ := group.Active(); active {
			return
		}
		_ = group.Teardown()
		m.mu.Lock()
		m.group = nil
		m.mu.Unlock()
	}
	if _, err := nlwifi.IfIndex(m.cfg.IfName); err == nil {
		_ = meshpoint.Remove(m.cfg)
	}
	formed, err := meshpoint.Form(m.cfg, 20*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "802.11s mesh:", err)
		return
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		_ = formed.Teardown()
		return
	}
	m.group = formed
	m.mu.Unlock()
	peers, _ := formed.Peers()
	fmt.Printf("802.11s mesh up: if=%s phy%d id=%q freq=%d bridge=%q peers=%d\n",
		m.cfg.IfName, m.cfg.Phy, m.cfg.MeshID, m.cfg.FrequencyMHz, m.cfg.Bridge, len(peers))
}

func (m *meshManager) markRadio(caps *radio.Capabilities) {
	if !m.wanted() {
		return
	}
	for i := range caps.Radios {
		if int(caps.Radios[i].Index) == m.cfg.Phy {
			caps.Radios[i].Backhaul = true
		}
	}
}

// close removes the runtime mesh interface on a clean daemon shutdown.
func (m *meshManager) close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopped = true
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	group := m.group
	m.group = nil
	m.mu.Unlock()
	if group != nil {
		_ = group.Teardown()
	}
}

// MeasuredPeers makes every directly peered MP available to the existing
// measured-link reporting pipeline.
func (m *meshManager) MeasuredPeers() []measuredPeer {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	group := m.group
	m.mu.Unlock()
	if group == nil {
		return nil
	}
	peers, err := group.Peers()
	if err != nil {
		return nil
	}
	out := make([]measuredPeer, 0, len(peers))
	for _, p := range peers {
		out = append(out, measuredPeer{LocalRadio: uint8(m.cfg.Phy), StaIfName: m.cfg.IfName, MAC: p.MAC, Backhaul: true})
	}
	return out
}

type multiPeerProvider []peerProvider

func (m multiPeerProvider) MeasuredPeers() []measuredPeer {
	var out []measuredPeer
	for _, provider := range m {
		if provider != nil {
			out = append(out, provider.MeasuredPeers()...)
		}
	}
	return out
}
