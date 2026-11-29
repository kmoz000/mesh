//go:build linux

package main

import (
	"errors"
	"time"

	"wantasticmesh/internal/backhaul"
)

// beginParentTrial reserves the single-link manager for one transaction.
// While reserved, neither the self-heal nor MLO standby worker may mutate its
// link. Adoption requires a separate verified ownership transition first.
func (m *backhaulManager) beginParentTrial() (*backhaul.Link, error) {
	if m == nil {
		return nil, errors.New("backhaul manager: unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.parentTrialActive || m.forming || m.standbyRepairing || m.mlo.wanted() ||
		!m.profileOwned || m.link == nil || !m.downAt.IsZero() {
		return nil, errors.New("backhaul manager: parent trial not eligible")
	}
	m.parentTrialActive = true
	return m.link, nil
}

func (m *backhaulManager) promoteParentTrial(oldLink, newLink *backhaul.Link,
	bssid string, frequency int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.parentTrialActive || oldLink == nil || newLink == nil || m.link != oldLink ||
		!m.profileOwned || m.mlo.link != nil {
		return errors.New("backhaul manager: parent trial link changed")
	}
	m.link = newLink
	m.cfg.BSSID = bssid
	m.cfg.ScanFreqMHz = frequency
	m.gen++
	return nil
}

func (m *backhaulManager) endParentTrial() {
	m.mu.Lock()
	m.parentTrialActive = false
	m.lastTry = time.Time{} // recheck the committed or restored link promptly
	m.mu.Unlock()
}

func (m *backhaulManager) parentTrialInProgress() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.parentTrialActive
}

func (m *backhaulManager) readyParentTrialLink() *backhaul.Link {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.parentTrialActive || m.forming || m.standbyRepairing || m.mlo.wanted() ||
		!m.profileOwned || m.link == nil || !m.downAt.IsZero() {
		return nil
	}
	return m.link
}

// claimAdoptedParentProfile transfers only control of the supplicant network
// profile after independent ownership proof. It never takes vdev teardown
// ownership, so existing platform-created T2 interfaces remain protected.
func (m *backhaulManager) claimAdoptedParentProfile(proof backhaul.ParentOwnershipProof) error {
	if m == nil || proof == nil {
		return errors.New("backhaul manager: missing owner proof")
	}
	m.mu.Lock()
	if m.parentTrialActive || m.forming || m.standbyRepairing || m.mlo.wanted() ||
		m.owned || m.profileOwned || m.link == nil || !m.downAt.IsZero() {
		m.mu.Unlock()
		return errors.New("backhaul manager: adopted profile not eligible")
	}
	m.parentTrialActive = true
	old := m.link
	m.mu.Unlock()
	claimed, err := backhaul.ClaimAdoptedParentLink(old, proof)
	m.mu.Lock()
	if err == nil && m.link == old {
		m.link = claimed
		m.profileOwned = true
		m.gen++
	} else if err == nil {
		claimed.Detach()
		err = errors.New("backhaul manager: adopted link changed during claim")
	}
	m.parentTrialActive = false
	m.mu.Unlock()
	if err == nil {
		old.Detach()
	}
	return err
}
