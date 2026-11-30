//go:build linux

package main

import (
	"errors"
	"os"
	"time"

	"wantasticmesh/internal/backhaul"
)

// mloIdleForParentTrialLocked distinguishes configured MLO from an MLO which
// owns (or may still own) a vdev. A failed join can leave a member behind even
// when the manager has no live MLO handle. Treat any uncertain sysfs result as
// occupied; the parent trial never removes these interfaces.
func (m *backhaulManager) mloIdleForParentTrialLocked(stat func(string) (os.FileInfo, error)) bool {
	if !m.mlo.wanted() {
		return true
	}
	if m.mlo.link != nil || m.mlo.state.Primary != "" || len(m.mlo.state.Active) != 0 ||
		m.mlo.cfg.MLDIfName == "" || len(m.mlo.cfg.Links) < 2 {
		return false
	}
	names := []string{m.mlo.cfg.MLDIfName}
	for _, member := range m.mlo.cfg.Links {
		if member.IfName == "" {
			return false
		}
		names = append(names, member.IfName)
	}
	for _, name := range names {
		_, err := stat("/sys/class/net/" + name)
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

// beginParentTrial reserves the single-link manager for one transaction.
// While reserved, neither the self-heal nor MLO standby worker may mutate its
// link. Adoption requires a separate verified ownership transition first.
func (m *backhaulManager) beginParentTrial() (*backhaul.Link, error) {
	if m == nil {
		return nil, errors.New("backhaul manager: unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.parentTrialActive || m.forming || m.standbyRepairing || !m.mloIdleForParentTrialLocked(os.Lstat) ||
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
		!m.profileOwned || !m.mloIdleForParentTrialLocked(os.Lstat) {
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
	if m.parentTrialActive || m.forming || m.standbyRepairing || !m.mloIdleForParentTrialLocked(os.Lstat) ||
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
	if m.parentTrialActive || m.forming || m.standbyRepairing || !m.mloIdleForParentTrialLocked(os.Lstat) ||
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
