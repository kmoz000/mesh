//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/nl80211"
)

// Multi-link backhaul. Where the radios share a multi-link wiphy (802.11be
// MLO), the manager joins one association that spans several radios instead of
// a single-radio link, and keeps the single link as the fallback:
//
//	WMESH_BACKHAUL_MLO_SSID    multi-link backhaul SSID (its presence enables this)
//	WMESH_BACKHAUL_MLO_RADIOS  radio netdevs to span, e.g. "wifi2,wifi3"
//	WMESH_BACKHAUL_MLO_FREQS   optional: the access point's frequency on each radio, same order
//
// The station prefers the multi-link association, restarts it when the
// supplicant gives up, falls back to the single link when it cannot be had,
// and returns to it once the multi-link network is seen on the air again.
type mloManager struct {
	cfg                 backhaul.MLOConfig
	link                *backhaul.MLO
	state               backhaul.MLOState
	fails               int       // consecutive failed (re)joins
	established         bool      // this process has observed a working MLO association
	hold                time.Time // no multi-link attempt before this
	scanned             time.Time // when the single link was last asked to look for the multi-link network
	standbyFirstTried   bool      // startup made one bounded dedicated-fallback attempt
	standbyFirstPending bool      // the next single-link Form is that bounded attempt
}

const (
	mloMLDName = "wmbhmld0"
	// mloJoinWait bounds one join. A join on pinned channels takes about 1.6 s.
	mloJoinWait = 8 * time.Second
	// mloMaxFails failed joins in a row send the station to its single link.
	mloMaxFails = 2
	// mloRetry is how long the single link is kept before looking again.
	mloRetry = 2 * time.Minute
	// A full-down association without a single-link fallback gets one bounded
	// rejoin attempt. An established association with fallback selects it after
	// a short retry. A working partial association is never torn down just to
	// recover capacity: doing so would interrupt its surviving path.
	mloStuckWait        = 3 * time.Second
	mloRejoiningGrace   = 4 * time.Second
	mloRecoveryJoinWait = 4 * time.Second
	mloFastFallbackWait = time.Second
	// A missing dedicated AP must not consume the entire initial formation
	// bound before an available MLO network can be attempted.
	mloInitialStandbyJoinWait = 6 * time.Second
)

func (m *mloManager) wanted() bool { return m != nil && m.cfg.SSID != "" }

func splitList(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
}

// configure reads the multi-link settings; psk is the derived backhaul key.
func (m *mloManager) configure(psk string) error {
	ssid := os.Getenv("WMESH_BACKHAUL_MLO_SSID")
	if ssid == "" {
		return nil
	}
	radios := splitList(os.Getenv("WMESH_BACKHAUL_MLO_RADIOS"))
	if len(radios) < 2 {
		return errors.New("WMESH_BACKHAUL_MLO_SSID set but WMESH_BACKHAUL_MLO_RADIOS does not name two or more radios")
	}
	freqs := splitList(os.Getenv("WMESH_BACKHAUL_MLO_FREQS"))
	if len(freqs) != 0 && len(freqs) != len(radios) {
		return errors.New("WMESH_BACKHAUL_MLO_FREQS must give one frequency per radio")
	}
	mldPhy := backhaul.MLDPhy()
	if mldPhy == "" {
		fmt.Fprintln(os.Stderr, "agent backhaul: this driver has no multi-link wiphy; using the single link only")
		return nil
	}
	cfg := backhaul.MLOConfig{MLDPhyName: mldPhy, MLDIfName: mloMLDName, SSID: ssid, SAEPassword: psk}
	for i, r := range radios {
		name, err := backhaul.PhyNameOf(r)
		if err != nil {
			return fmt.Errorf("multi-link radio %q: %w", r, err)
		}
		idx, err := backhaul.PhyIndexOf(r)
		if err != nil {
			return fmt.Errorf("multi-link radio %q: %w", r, err)
		}
		l := backhaul.MLOLinkConfig{PhyName: name, Phy: idx, IfName: "wmbhml" + strconv.Itoa(i)}
		if len(freqs) != 0 {
			if l.FreqMHz, err = strconv.Atoi(freqs[i]); err != nil {
				return fmt.Errorf("multi-link frequency %q: %w", freqs[i], err)
			}
		}
		cfg.Links = append(cfg.Links, l)
	}
	m.cfg = cfg
	return nil
}

func (m *mloManager) anyLinkExists() bool {
	for _, l := range m.cfg.Links {
		if _, err := os.Stat("/sys/class/net/" + l.IfName); err == nil {
			return true
		}
	}
	return false
}

func (m *mloManager) freqs() []int {
	var f []int
	for _, l := range m.cfg.Links {
		if l.FreqMHz > 0 {
			f = append(f, l.FreqMHz)
		}
	}
	return f
}

// A fallback on a separate radio can remain associated during MLO joins.
// QSDK must not create an MLO link station on a radio already carrying the
// single-link station, so the shared-radio case still uses break-before-make.
func singleRadioSharedWithMLO(singlePhy int, links []backhaul.MLOLinkConfig) bool {
	if len(links) == 0 {
		return true
	}
	for _, l := range links {
		if l.Phy == singlePhy {
			return true
		}
	}
	return false
}

func (m *backhaulManager) mloRadiosAvailable(now time.Time, ownedSingle string) bool {
	// An incomplete MLO configuration fails in FormMLO before any interface
	// operation. Skip the platform inventory in that case so the normal
	// configuration error remains visible.
	if m.mlo.cfg.MLDPhyName == "" || len(m.mlo.cfg.Links) < 2 {
		return true
	}
	list := nl80211.Interfaces
	if m.mloInterfaces != nil {
		list = m.mloInterfaces
	}
	interfaces, err := list()
	if err == nil {
		if occupied := foreignMLOStation(interfaces, m.mlo.cfg.Links, ownedSingle); occupied != "" {
			err = fmt.Errorf("MLO radio still carries station %s", occupied)
		}
	}
	if err == nil {
		return true
	}
	m.mu.Lock()
	m.mlo.hold = now.Add(mloRetry)
	m.mu.Unlock()
	fmt.Fprintln(os.Stderr, "agent backhaul:", err)
	return false
}

// A missing secondary link alone does not justify interrupting an associated
// primary. Restart only after the whole association has remained down long
// enough to rule out a transient supplicant state transition.
func mloNeedsRejoin(st backhaul.MLOState, stateErr error, downFor time.Duration) bool {
	if st.Primary != "" {
		return false
	}
	if downFor < mloStuckWait {
		return false
	}
	if stateErr != nil {
		return true
	}
	return !st.Rejoining || downFor >= mloRejoiningGrace
}

// A previously working MLO association can use the configured single-link AP
// as its recovery target after a short supplicant retry. This path is used
// only when the entire association is down, so a surviving primary is kept.
func mloFastFallbackDue(st backhaul.MLOState, stateErr error, established, fallbackConfigured bool, downFor time.Duration) bool {
	return stateErr == nil && st.Primary == "" && established && fallbackConfigured && downFor >= mloFastFallbackWait
}

// A dedicated standby must prove it is still associated before a fast route
// handoff. The shared-radio path has no concurrent station to inspect: it
// forms its fallback after the MLO link vdevs leave the radio.
func mloFastFallbackReady(sharedRadio bool, single *backhaul.Link) bool {
	if sharedRadio {
		return true
	}
	if single == nil {
		return false
	}
	matched, err := single.Matches()
	return err == nil && matched
}

// A daemon restart can find the single-link fallback already associated.
// Adopt it before trying MLO: tearing down that live vdev first can strand its
// backhaul address for the duration of multiple failed MLO joins.
func (m *backhaulManager) adoptExistingSingle(now time.Time) bool {
	if _, err := os.Stat("/sys/class/net/" + m.cfg.IfName); err != nil {
		return false
	}
	l, err := backhaul.Attach(m.cfg)
	if err != nil {
		return false
	}
	matched, err := l.Matches()
	if err != nil || !matched {
		l.Detach()
		return false
	}
	m.mu.Lock()
	if m.link != nil || m.mlo.link != nil {
		m.mu.Unlock()
		l.Detach()
		return false
	}
	m.link, m.owned, m.downAt = l, false, time.Time{}
	m.standbyConfirmedLink, m.standbyConfirmedAt = l, time.Now()
	sharedRadio := singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links)
	if sharedRadio {
		m.mlo.hold = now.Add(mloRetry)
	}
	m.gen++
	m.mu.Unlock()
	_ = l.KeepAwake()
	if sharedRadio {
		fmt.Printf("agent backhaul observed: %s <-> %s; holding single-link fallback before MLO retry\n", m.cfg.IfName, l.PeerBSSID())
	} else {
		fmt.Printf("agent backhaul observed: %s <-> %s; independent single-link fallback ready\n", m.cfg.IfName, l.PeerBSSID())
	}
	return true
}

// A conventional wmbh* name does not prove this process created the current
// station. In particular, startup adopts the platform's live wmbhsta0 with
// owned=false. Never tear that station down to promote MLO.
func (m *backhaulManager) ownsSingleForMLO(single *backhaul.Link) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return single != nil && m.link == single && m.owned
}

// workMLO is the multi-link half of work. handled is false when the single
// link should be (or stay) in charge; up follows work's meaning: keep checking
// at the base cadence instead of backing off.
func (m *backhaulManager) workMLO() (handled, up bool) {
	m.mu.Lock()
	ml, hold, single, owned := m.mlo.link, m.mlo.hold, m.link, m.owned
	m.mu.Unlock()
	now := time.Now()
	if ml == nil {
		sharedRadio := singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links)
		// After a daemon restart both a standby single station and the former
		// MLO links can exist. Prefer a confirmed live MLO before adopting the
		// standby path, which would otherwise hold promotion for mloRetry.
		if single == nil && !sharedRadio && m.mlo.anyLinkExists() {
			if a, err := backhaul.AttachMLO(m.mlo.cfg); err == nil {
				if st, stateErr := a.State(); stateErr == nil && st.Primary != "" {
					m.mloJoinedVerified(a, "observed", st)
					return true, true
				}
				a.Detach()
			}
		}
		if single == nil && m.adoptExistingSingle(now) {
			return true, true
		}
		if single == nil && !sharedRadio {
			// Prefer an independent fallback, but a missing AP must not
			// block an otherwise viable MLO association after one bounded try.
			if !m.mlo.standbyFirstTried {
				m.mlo.standbyFirstTried = true
				m.mlo.standbyFirstPending = true
				return false, false
			}
		}
		if now.Before(hold) {
			return false, false
		}
		ownedSingle := ""
		if single != nil && sharedRadio && m.ownsSingleForMLO(single) {
			ownedSingle = m.cfg.IfName
		}
		if !m.mloRadiosAvailable(now, ownedSingle) {
			return false, false
		}
		// A conventional name alone cannot establish ownership of an existing
		// station vdev, including one with no live link handle.
		if single == nil && sharedRadio && m.mlo.anyLinkExists() {
			return m.adoptMLO()
		}
		if single != nil && sharedRadio {
			if !m.ownsSingleForMLO(single) || !m.mloVisible(single, now) ||
				!m.ownsSingleForMLO(single) {
				return false, false
			}
			_ = single.Teardown() // a radio carries one station vdev at a time
			m.mu.Lock()
			m.link, m.owned, m.downAt = nil, false, time.Time{}
			m.gen++
			m.mu.Unlock()
			fmt.Printf("agent backhaul: multi-link network %q is on the air; leaving %s for it\n", m.mlo.cfg.SSID, m.cfg.IfName)
		} else if single == nil {
			if _, err := os.Stat("/sys/class/net/" + m.cfg.IfName); err == nil {
				if !owned {
					return false, false // a station this daemon does not own holds the radio
				}
				if stale, aerr := backhaul.Attach(m.cfg); aerr == nil {
					_ = stale.Teardown()
				}
			}
		}
		if m.mlo.anyLinkExists() {
			return m.adoptMLO()
		}
		formed, err := backhaul.FormMLO(m.mlo.cfg, mloJoinWait)
		if err != nil {
			fmt.Fprintln(os.Stderr, "agent backhaul:", err)
			return m.mloFailed(nil)
		}
		if !m.mloJoined(formed, "up") {
			return m.mloFailed(formed)
		}
		return true, true
	}
	st, err := ml.State()
	if err == nil && st.Primary != "" {
		m.mu.Lock()
		changed := len(st.Active) != len(m.mlo.state.Active) || st.Primary != m.mlo.state.Primary
		m.mlo.state, m.mlo.fails, m.mlo.established, m.downAt = st, 0, true, time.Time{}
		if changed {
			m.gen++
		}
		m.mu.Unlock()
		if changed {
			_ = ml.KeepAwake()
			fmt.Printf("agent backhaul multi-link: %d of %d links active (%s)\n", len(st.Active), len(m.mlo.cfg.Links), strings.Join(st.Active, ","))
		}
		m.maybeMaintainStandby(now)
		return true, true
	}
	m.mu.Lock()
	if m.downAt.IsZero() {
		m.downAt = now
		m.mlo.state = backhaul.MLOState{}
		m.gen++
	}
	since := now.Sub(m.downAt)
	established := m.mlo.established
	m.mu.Unlock()
	if mloFastFallbackDue(st, err, established, m.wanted(), since) {
		sharedRadio := singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links)
		m.mu.Lock()
		standbyRepairing := m.standbyRepairing
		m.mu.Unlock()
		if !standbyRepairing && mloFastFallbackReady(sharedRadio, single) {
			fmt.Printf("agent backhaul multi-link down: selecting single-link fallback after %s\n", since.Truncate(time.Millisecond))
			return m.mloFailed(ml)
		}
	}
	// The supplicant rejoins by itself in about half a second, and between
	// two of its steps a link can read DISCONNECTED for a moment. Restarting
	// costs several seconds, so it waits until the station has plainly given
	// up (idle for mloStuckWait) or has been trying for too long.
	if !mloNeedsRejoin(st, err, since) {
		return true, true
	}
	fmt.Printf("agent backhaul multi-link down: %s; restarting it\n", m.mlo.cfg.MLDIfName)
	if rerr := ml.Rejoin(mloRecoveryJoinWait); rerr != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", rerr)
		return m.mloFailed(ml)
	}
	if !m.mloJoined(ml, "up again") {
		return m.mloFailed(ml)
	}
	return true, true
}

// A dedicated fallback is checked on its own worker so a slow SAE attempt
// cannot delay observation of MLO loss. The single-link worker waits while
// this worker owns the fallback vdev; the MLO worker continues every tick.
func (m *backhaulManager) maybeMaintainStandby(now time.Time) {
	if singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links) {
		return
	}
	m.mu.Lock()
	if m.standbyRepairing || now.Before(m.standbyRetryAt) || m.mlo.link == nil || m.mlo.state.Primary == "" {
		m.mu.Unlock()
		return
	}
	m.standbyRepairing = true
	m.mu.Unlock()
	go m.maintainStandby()
}

func (m *backhaulManager) maintainStandby() {
	good := false
	grace := false
	defer func() {
		m.mu.Lock()
		m.standbyRepairing = false
		now := time.Now()
		switch {
		case good:
			m.standbyWait = 0
			m.standbyRetryAt = now.Add(backhaulCheck)
		case grace:
			m.standbyRetryAt = now.Add(time.Second)
		default:
			if m.standbyWait < time.Second {
				m.standbyWait = time.Second
			} else if m.standbyWait < backhaulMaxWait {
				m.standbyWait *= 2
				if m.standbyWait > backhaulMaxWait {
					m.standbyWait = backhaulMaxWait
				}
			}
			m.standbyRetryAt = now.Add(m.standbyWait)
		}
		m.mu.Unlock()
	}()

	m.mu.Lock()
	link, owned := m.link, m.owned
	m.mu.Unlock()
	if link != nil {
		if matched, err := link.Matches(); err == nil && matched {
			m.mu.Lock()
			m.standbyDownAt = time.Time{}
			if m.link == link {
				m.standbyConfirmedLink, m.standbyConfirmedAt = link, time.Now()
			}
			if m.mlo.link == nil && !m.downAt.IsZero() {
				m.downAt = time.Time{}
				m.gen++
			}
			m.mu.Unlock()
			good = true
			return
		}
		m.mu.Lock()
		if m.standbyConfirmedLink == link {
			m.standbyConfirmedLink, m.standbyConfirmedAt = nil, time.Time{}
		}
		if m.standbyDownAt.IsZero() {
			m.standbyDownAt = time.Now()
		}
		downFor := time.Since(m.standbyDownAt)
		m.mu.Unlock()
		if downFor < backhaulGrace {
			grace = true // allow supplicant to reconnect without vdev churn
			return
		}
		if !owned {
			return // platform-owned vdev is never removed by this worker
		}
		if err := link.Teardown(); err != nil {
			fmt.Fprintln(os.Stderr, "agent backhaul standby teardown:", err)
			return
		}
		m.mu.Lock()
		if m.link == link {
			m.link, m.owned = nil, false
			m.standbyConfirmedLink, m.standbyConfirmedAt = nil, time.Time{}
		}
		m.mu.Unlock()
	}

	// An interface left by another process is observed but never replaced.
	if _, err := os.Stat("/sys/class/net/" + m.cfg.IfName); err == nil {
		attached, err := backhaul.Attach(m.cfg)
		if err != nil {
			return
		}
		matched, matchErr := attached.Matches()
		if matchErr != nil || !matched {
			attached.Detach()
			return
		}
		m.mu.Lock()
		if m.link == nil {
			m.link, m.owned = attached, false
			m.standbyDownAt = time.Time{}
			m.standbyConfirmedLink, m.standbyConfirmedAt = attached, time.Now()
			if m.mlo.link == nil {
				m.downAt = time.Time{}
				m.gen++
			}
			good = true
		} else {
			attached.Detach()
		}
		m.mu.Unlock()
		return
	}
	if err := backhaul.CheckAPChannel(m.cfg.Phy, m.cfg.ScanFreqMHz); err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul standby:", err)
		return
	}
	formed, err := backhaul.Form(m.cfg, 8*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul standby:", err)
		return
	}
	matched, matchErr := formed.Matches()
	replaced, teardown := m.finishFormedStandby(formed, matchErr == nil && matched, time.Now())
	if replaced != nil && replaced != formed {
		replaced.Detach() // another worker adopted this same vdev during Form
	}
	if teardown {
		_ = formed.Teardown()
		if matchErr != nil {
			fmt.Fprintln(os.Stderr, "agent backhaul standby verification:", matchErr)
		}
		return
	}
	good = true
	_ = formed.KeepAwake()
	fmt.Printf("agent backhaul standby up: %s <-> %s\n", m.cfg.IfName, formed.PeerBSSID())
}

// finishFormedStandby publishes a newly formed vdev only after its current
// supplicant status matches the configured AP. A concurrent startup worker can
// have adopted this same vdev during Form; replace that borrowed handle with
// the owning handle, then detach the borrowed one without removing the vdev.
// On failed verification, route selection is cleared before caller teardown.
func (m *backhaulManager) finishFormedStandby(formed *backhaul.Link, matched bool, now time.Time) (replaced *backhaul.Link, teardown bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	replaced = m.link
	if matched {
		m.link, m.owned = formed, true
		m.standbyDownAt = time.Time{}
		m.standbyConfirmedLink, m.standbyConfirmedAt = formed, now
		if m.mlo.link == nil {
			m.downAt = time.Time{}
			m.gen++
		}
		return replaced, false
	}
	if replaced != nil {
		m.link, m.owned = nil, false
		m.gen++
	}
	m.standbyConfirmedLink, m.standbyConfirmedAt = nil, time.Time{}
	m.standbyDownAt = now
	if m.mlo.link == nil && m.downAt.IsZero() {
		m.downAt = now
		m.gen++
	}
	return replaced, true
}

// adoptMLO takes over links left by an earlier run of the daemon.
func (m *backhaulManager) adoptMLO() (handled, up bool) {
	a, err := backhaul.AttachMLO(m.mlo.cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", err)
		return m.mloFailed(nil)
	}
	if st, serr := a.State(); serr == nil && st.Primary != "" {
		m.mloJoinedVerified(a, "observed", st)
		return true, true
	}
	if rerr := a.Rejoin(mloJoinWait); rerr != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", rerr)
		return m.mloFailed(a)
	}
	if !m.mloJoined(a, "up") {
		return m.mloFailed(a)
	}
	return true, true
}

// mloJoined checks the association again after a successful join wait. A
// STATUS failure or vanished primary must not publish an unusable MLD route.
func (m *backhaulManager) mloJoined(ml *backhaul.MLO, what string) bool {
	st, err := ml.State()
	if err != nil || st.Primary == "" {
		fmt.Fprintf(os.Stderr, "agent backhaul: multi-link %s lost its association before publication: %v\n", what, err)
		return false
	}
	m.mloJoinedVerified(ml, what, st)
	return true
}

// mloJoinedVerified publishes the snapshot already verified by a startup
// adoption read, avoiding a second STATUS read that could fail transiently.
func (m *backhaulManager) mloJoinedVerified(ml *backhaul.MLO, what string, st backhaul.MLOState) {
	m.mu.Lock()
	m.mlo.link, m.mlo.state, m.mlo.fails, m.mlo.established = ml, st, 0, true
	m.mlo.standbyFirstTried = false
	m.mlo.standbyFirstPending = false
	m.downAt = time.Time{}
	m.gen++
	m.mu.Unlock()
	if err := ml.KeepAwake(); err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul: could not turn power save off:", err)
	}
	fmt.Printf("agent backhaul multi-link %s: %s, %d of %d links active (%s)\n",
		what, ml.IfName(), len(st.Active), len(m.mlo.cfg.Links), strings.Join(st.Active, ","))
}

// mloFailed counts a failed join. Below the limit the next tick tries again
// (with work's backoff); at the limit the links are removed and the single
// link takes over for mloRetry.
func (m *backhaulManager) mloFailed(ml *backhaul.MLO) (handled, up bool) {
	// A dedicated standby may have lost its own association while MLO was
	// carrying traffic. Validate it before the route selector can see it as
	// the replacement path. The normal single-link worker will reconnect it.
	standbyDown := false
	m.mu.Lock()
	standby := m.link
	disjoint := !singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links)
	standbyRepairing := m.standbyRepairing
	m.mu.Unlock()
	if disjoint && standbyRepairing {
		standbyDown = true // the repair worker may be tearing it down
	} else if disjoint && standby != nil {
		matched, err := standby.Matches()
		standbyDown = err != nil || !matched
	}
	m.mu.Lock()
	m.mlo.fails++
	if m.mlo.fails < mloMaxFails && !m.mlo.established {
		// An unverified join must not appear as the selected MLD route. Keep
		// its vdevs for the next attach/rejoin attempt, but no live handle.
		if m.mlo.link != nil {
			m.mlo.link, m.mlo.state = nil, backhaul.MLOState{}
			m.gen++
		}
		m.mu.Unlock()
		if ml != nil {
			ml.Detach()
		}
		return true, false
	}
	if ml == nil {
		ml = m.mlo.link
	}
	m.mlo.link, m.mlo.state, m.mlo.fails = nil, backhaul.MLOState{}, 0
	m.mlo.hold = time.Now().Add(mloRetry)
	m.mlo.scanned = time.Time{}
	m.downAt = time.Time{}
	if standbyDown && m.link == standby {
		m.downAt = time.Now()
	}
	m.wait = backhaulCheck / 2
	m.gen++
	m.mu.Unlock()
	if ml != nil {
		_ = ml.Teardown()
	} else {
		_ = backhaul.RemoveMLOLinks(m.mlo.cfg)
	}
	fmt.Printf("agent backhaul: multi-link unavailable; using the single link %s and looking again in %s\n", m.cfg.IfName, mloRetry)
	return false, false
}

// mloVisible decides whether to leave a working single link: only when the
// multi-link network was seen in a scan asked for on an earlier tick.
func (m *backhaulManager) mloVisible(single *backhaul.Link, now time.Time) bool {
	m.mu.Lock()
	scanned := m.mlo.scanned
	m.mu.Unlock()
	if scanned.IsZero() {
		if err := single.Scan(m.mlo.freqs()); err == nil {
			m.mu.Lock()
			m.mlo.scanned = now
			m.mu.Unlock()
		}
		return false
	}
	if now.Sub(scanned) < 3*time.Second {
		return false
	}
	// SCAN_RESULTS may retain an MLO BSS long after the AP stops. Only a BSS
	// detail updated within the last five seconds can justify tearing down a
	// forwarding single-link station for an MLO attempt.
	seen, err := single.SeesFresh(m.mlo.cfg.SSID, m.mlo.freqs(), 5)
	m.mu.Lock()
	m.mlo.scanned = time.Time{}
	if err != nil || !seen {
		m.mlo.hold = now.Add(mloRetry)
	}
	m.mu.Unlock()
	return err == nil && seen
}

// mloPeers reports every active link's access point for measurement.
func (m *backhaulManager) mloPeers() []measuredPeer {
	var out []measuredPeer
	for _, name := range m.mlo.state.Active {
		for _, l := range m.mlo.cfg.Links {
			if l.IfName != name || m.mlo.state.PeerBSSIDs[name] == "" {
				continue
			}
			out = append(out, measuredPeer{LocalRadio: uint8(l.Phy), StaIfName: name, MAC: parseMAC(m.mlo.state.PeerBSSIDs[name]), Backhaul: true})
		}
	}
	return out
}
