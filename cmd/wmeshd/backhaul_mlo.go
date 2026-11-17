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
	cfg        backhaul.MLOConfig
	link       *backhaul.MLO
	state      backhaul.MLOState
	fails      int       // consecutive failed (re)joins
	hold       time.Time // no multi-link attempt before this
	scanned    time.Time // when the single link was last asked to look for the multi-link network
	degraded   time.Time // since when fewer links than configured are active
	lastRejoin time.Time
}

const (
	mloMLDName = "wmbhmld0"
	// ownIfPrefix marks interface names that only this daemon creates.
	ownIfPrefix = "wmbh"
	// mloJoinWait bounds one join. A join on pinned channels takes about 1.6 s.
	mloJoinWait = 8 * time.Second
	// mloMaxFails failed joins in a row send the station to its single link.
	mloMaxFails = 2
	// mloRetry is how long the single link is kept before looking again.
	mloRetry = 2 * time.Minute
	// mloDegradedWait and mloRejoinEvery pace the restart of an association
	// that is up on fewer links than configured: a restart costs about 1.4 s
	// of traffic, so it is tried rarely while the reduced link still works.
	// mloStuckWait is how long a station that is neither joined nor trying
	// is left alone before it is restarted.
	mloStuckWait    = 3 * time.Second
	mloDegradedWait = 10 * time.Second
	mloRejoinEvery  = time.Minute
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

func (m *mloManager) linksExist() bool {
	for _, l := range m.cfg.Links {
		if _, err := os.Stat("/sys/class/net/" + l.IfName); err != nil {
			return false
		}
	}
	return true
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

// workMLO is the multi-link half of work. handled is false when the single
// link should be (or stay) in charge; up follows work's meaning: keep checking
// at the base cadence instead of backing off.
func (m *backhaulManager) workMLO() (handled, up bool) {
	m.mu.Lock()
	ml, hold, single, owned := m.mlo.link, m.mlo.hold, m.link, m.owned
	m.mu.Unlock()
	now := time.Now()
	if ml == nil {
		if now.Before(hold) {
			return false, false
		}
		if m.mlo.linksExist() {
			return m.adoptMLO()
		}
		// A station under the daemon's own name prefix was made by an earlier
		// run of it and may be replaced; any other belongs to the platform.
		ours := owned || strings.HasPrefix(m.cfg.IfName, ownIfPrefix)
		if single != nil {
			if !ours || !m.mloVisible(single, now) {
				return false, false
			}
			_ = single.Teardown() // a radio carries one station vdev at a time
			m.mu.Lock()
			m.link, m.owned, m.downAt = nil, false, time.Time{}
			m.gen++
			m.mu.Unlock()
			fmt.Printf("agent backhaul: multi-link network %q is on the air; leaving %s for it\n", m.mlo.cfg.SSID, m.cfg.IfName)
		} else if _, err := os.Stat("/sys/class/net/" + m.cfg.IfName); err == nil {
			if !ours {
				return false, false // a station this daemon does not own holds the radio
			}
			if stale, aerr := backhaul.Attach(m.cfg); aerr == nil {
				_ = stale.Teardown()
			}
		}
		formed, err := backhaul.FormMLO(m.mlo.cfg, mloJoinWait)
		if err != nil {
			fmt.Fprintln(os.Stderr, "agent backhaul:", err)
			return m.mloFailed(nil)
		}
		m.mloJoined(formed, "up")
		return true, true
	}
	st, err := ml.State()
	if err == nil && st.Primary != "" {
		m.mu.Lock()
		changed := len(st.Active) != len(m.mlo.state.Active) || st.Primary != m.mlo.state.Primary
		m.mlo.state, m.mlo.fails, m.downAt = st, 0, time.Time{}
		complete := st.Complete(len(m.mlo.cfg.Links))
		if complete {
			m.mlo.degraded = time.Time{}
		} else if m.mlo.degraded.IsZero() {
			m.mlo.degraded = now
		}
		restart := !complete && now.Sub(m.mlo.degraded) >= mloDegradedWait && now.Sub(m.mlo.lastRejoin) >= mloRejoinEvery
		if restart {
			m.mlo.lastRejoin = now
		}
		if changed {
			m.gen++
		}
		m.mu.Unlock()
		if changed {
			_ = ml.KeepAwake()
			fmt.Printf("agent backhaul multi-link: %d of %d links active (%s)\n", len(st.Active), len(m.mlo.cfg.Links), strings.Join(st.Active, ","))
		}
		if restart {
			fmt.Printf("agent backhaul multi-link: restarting to recover the missing link\n")
			if rerr := ml.Rejoin(mloJoinWait); rerr != nil {
				return m.mloFailed(ml)
			}
		}
		return true, true
	}
	m.mu.Lock()
	if m.downAt.IsZero() {
		m.downAt = now
		m.mlo.state = backhaul.MLOState{}
		m.gen++
	}
	since := now.Sub(m.downAt)
	m.mu.Unlock()
	// The supplicant rejoins by itself in about half a second, and between
	// two of its steps a link can read DISCONNECTED for a moment. Restarting
	// costs several seconds, so it waits until the station has plainly given
	// up (idle for mloStuckWait) or has been trying for too long.
	if err == nil && ((st.Rejoining && since < backhaulGrace) || since < mloStuckWait) {
		return true, true
	}
	fmt.Printf("agent backhaul multi-link down: %s; restarting it\n", m.mlo.cfg.MLDIfName)
	if rerr := ml.Rejoin(mloJoinWait); rerr != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", rerr)
		return m.mloFailed(ml)
	}
	m.mloJoined(ml, "up again")
	return true, true
}

// adoptMLO takes over links left by an earlier run of the daemon.
func (m *backhaulManager) adoptMLO() (handled, up bool) {
	a, err := backhaul.AttachMLO(m.mlo.cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", err)
		return m.mloFailed(nil)
	}
	if st, serr := a.State(); serr == nil && st.Primary != "" {
		m.mloJoined(a, "observed")
		return true, true
	}
	if rerr := a.Rejoin(mloJoinWait); rerr != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", rerr)
		return m.mloFailed(a)
	}
	m.mloJoined(a, "up")
	return true, true
}

func (m *backhaulManager) mloJoined(ml *backhaul.MLO, what string) {
	st, _ := ml.State()
	m.mu.Lock()
	m.mlo.link, m.mlo.state, m.mlo.fails = ml, st, 0
	m.mlo.degraded, m.downAt = time.Time{}, time.Time{}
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
	m.mu.Lock()
	m.mlo.fails++
	if m.mlo.fails < mloMaxFails {
		if ml != nil && m.mlo.link == nil {
			m.mlo.link = ml
		}
		m.mu.Unlock()
		return true, false
	}
	if ml == nil {
		ml = m.mlo.link
	}
	m.mlo.link, m.mlo.state, m.mlo.fails = nil, backhaul.MLOState{}, 0
	m.mlo.hold = time.Now().Add(mloRetry)
	m.mlo.scanned = time.Time{}
	m.downAt = time.Time{}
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
	seen, err := single.Sees(m.mlo.cfg.SSID)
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
