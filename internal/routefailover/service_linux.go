//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"net/netip"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/iproute"
)

// NewLinuxOwner excludes other cameshd address managers in this network
// namespace. The kernel releases the abstract socket when its owner exits.
func NewLinuxOwner(cfg Config) (*Manager, error) {
	m, err := New(cfg, LinuxOps{})
	if err != nil {
		return nil, err
	}
	ip := netip.MustParsePrefix(m.cfg.Address).Addr()
	keys := []string{"@cameshd-route-" + ip.String()}
	if m.cfg.ServiceHost != "" {
		keys = append(keys, "@cameshd-route-host-"+m.cfg.ServiceHost)
	}
	sort.Strings(keys)
	var leases routeLeases
	for _, key := range keys {
		c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: key, Net: "unixgram"})
		if err != nil {
			_ = leases.Close()
			return nil, fmt.Errorf("routefailover: acquire dedicated route %s: %w", key, err)
		}
		leases = append(leases, c)
	}
	m.lease = leases
	return m, nil
}

type routeLeases []io.Closer

func (leases routeLeases) Close() error {
	for _, lease := range leases {
		_ = lease.Close()
	}
	return nil
}

func (m *Manager) Close() {
	if m != nil && m.lease != nil {
		_ = m.lease.Close()
		m.lease = nil
	}
}

// owned verifies a pre-existing address and route without creating either.
func (m *Manager) owned(name string) error {
	if err := m.checkAddressOwners(); err != nil {
		return err
	}
	got, err := m.address(name)
	if err != nil {
		return err
	}
	state, err := m.route()
	if err != nil {
		return err
	}
	if !got || !state.hasManaged || state.managed.Device != name || state.externalPreferred {
		return errors.New("dedicated address and preferred route do not both belong to selected interface")
	}
	return nil
}

type serviceCheck func(context.Context, string, netip.Addr, netip.AddrPort) (bool, error)

const serviceDialTimeout = 400 * time.Millisecond

type serviceDialResult struct {
	ok, timeout bool
	handshake   time.Duration
}

type timedServiceCheck func(context.Context, string, netip.Addr, netip.AddrPort, time.Duration) (serviceDialResult, error)

func tcpService(ctx context.Context, iface string, src netip.Addr, dst netip.AddrPort) (bool, error) {
	r, err := timedTCPService(ctx, iface, src, dst, serviceDialTimeout)
	return r.ok, err
}

func timedTCPService(ctx context.Context, iface string, src netip.Addr, dst netip.AddrPort, budget time.Duration) (serviceDialResult, error) {
	b, err := ip("-4", "route", "get", dst.Addr().String(), "from", src.String())
	if err != nil {
		return serviceDialResult{}, err
	}
	if !iproute.MatchesLookup(b, iface, src.String(), dst.Addr().String()) {
		return serviceDialResult{}, fmt.Errorf("unverified %s to %s route on %s", src, dst, iface)
	}
	d := net.Dialer{Timeout: budget, LocalAddr: &net.TCPAddr{IP: net.IP(src.AsSlice())}, Control: func(_, _ string, rc syscall.RawConn) error {
		var setErr error
		if err := rc.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
		}); err != nil {
			return err
		}
		return setErr
	}}
	started := time.Now()
	c, err := d.DialContext(ctx, "tcp4", dst.String())
	if err == nil {
		elapsed := time.Since(started)
		c.Close()
		return serviceDialResult{ok: true, handshake: elapsed}, nil
	}
	if ctx.Err() != nil {
		return serviceDialResult{}, ctx.Err()
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return serviceDialResult{timeout: true}, nil
	}
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.ECONNREFUSED) {
		return serviceDialResult{}, nil
	}
	return serviceDialResult{}, err
}

func associatedOnDisjointRadios(ctx context.Context, cfg Config) error {
	return verifyDisjointStations(ctx, cfg, false)
}

func verifyDisjointStations(ctx context.Context, cfg Config, allowDetachedPrimary bool) error {
	primaryPHY, err := stationPHY(cfg.MLO)
	if err != nil {
		return err
	}
	standbyPHY, err := stationPHY(cfg.Single)
	if err != nil || primaryPHY == standbyPHY {
		return errors.New("dedicated fallback PHY is not disjoint")
	}
	return verifyStationLinks(ctx, cfg, allowDetachedPrimary)
}

func verifyStationLinks(ctx context.Context, cfg Config, allowDetachedPrimary bool) error {
	if err := verifyStationLink(ctx, cfg.MLO, true, allowDetachedPrimary); err != nil {
		return err
	}
	return verifyStationLink(ctx, cfg.Single, false, false)
}

// Only a pinned, managed single-link interface with an explicit kernel
// disassociation may report this result. Lookup and identity errors stay distinct.
var errStandbyDetached = errors.New("standby station is disconnected")

func verifyManagedStation(ctx context.Context, name string) error {
	read, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	info, err := exec.CommandContext(read, "iw", "dev", name, "info").Output()
	if err != nil || !strings.Contains("\n"+string(info)+"\n", "\n\ttype managed\n") {
		return fmt.Errorf("cannot verify detached station type on %s", name)
	}
	return nil
}

func verifyStationLink(ctx context.Context, name string, isMLD, allowDetached bool) error {
	link, err := stationLink(ctx, name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(link) == "Not connected." {
		if err := verifyManagedStation(ctx, name); err != nil {
			return err
		}
		if !isMLD {
			return errStandbyDetached
		}
		if allowDetached {
			return nil
		}
	}
	hasAffiliatedLinks := false
	for _, line := range strings.Split(link, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 4 && fields[0] == "Link" && fields[2] == "BSSID" {
			hasAffiliatedLinks = true
			break
		}
	}
	if !strings.HasPrefix(link, "Connected to ") || isMLD != hasAffiliatedLinks {
		return fmt.Errorf("unverified station association on %s", name)
	}
	return nil
}

// RecoverService observes a dedicated routed MLD and a pre-associated standby.
// A move requires sustained loss, working standby service and exclusive
// ownership of the routed address. It retains a verified move.
func (m *Manager) RecoverService(ctx context.Context, standby netip.Addr, dst netip.AddrPort, out io.Writer) error {
	if err := associatedOnDisjointRadios(ctx, m.cfg); err != nil {
		return err
	}
	return m.recoverService(ctx, standby, dst, out, tcpService, associatedOnDisjointRadios, 250*time.Millisecond, "service_verified_on_disjoint_fallback")
}

// Keep the last six independent TCP results. A single success breaks a
// full outage but does not erase persistent intermittent forwarding loss.
type serviceProbeWindow struct {
	samples  uint8
	failures uint8
}

func (w *serviceProbeWindow) observe(ok bool) {
	const size = 6
	if w.samples < size {
		w.samples++
	}
	w.failures = (w.failures << 1) & ((1 << size) - 1)
	if !ok {
		w.failures |= 1
	}
}

func (w serviceProbeWindow) outage() bool { return w.failures&7 == 7 }

func (w serviceProbeWindow) intermittent() bool {
	return w.samples == 6 && w.failures&1 != 0 && bits.OnesCount8(w.failures) >= 4
}

func (m *Manager) recoverService(ctx context.Context, standby netip.Addr, dst netip.AddrPort, out io.Writer, check serviceCheck, associated func(context.Context, Config) error, interval time.Duration, successLabel string) error {
	return m.recoverServiceWithBaseline(ctx, standby, dst, out, check, associated, interval, successLabel, true, nil)
}

// The daemon worker permits a cold start into a forwarding outage after
// exact route ownership and station identity have already been established.
// The standalone diagnostic retains its stricter healthy-primary baseline.
func (m *Manager) recoverServiceWithBaseline(ctx context.Context, standby netip.Addr, dst netip.AddrPort, out io.Writer, check serviceCheck, associated func(context.Context, Config) error, interval time.Duration, successLabel string, requireHealthyPrimary bool, wired timedServiceCheck) error {
	primary := netip.MustParsePrefix(m.cfg.Address).Addr()
	if m.cfg.ServiceHost != "" && dst.Addr().String() != m.cfg.ServiceHost {
		return errors.New("service endpoint must match the dedicated service host route")
	}
	if !standby.Is4() || !dst.Addr().Is4() || !standby.IsGlobalUnicast() || !dst.Addr().IsGlobalUnicast() || standby == primary || standby == dst.Addr() || primary == dst.Addr() || dst.Port() == 0 {
		return errors.New("distinct unicast primary, standby source and service endpoint required")
	}
	if err := m.owned(m.cfg.MLO); err != nil {
		return err
	}
	probe := func(iface string, src netip.Addr) (bool, error) { return check(ctx, iface, src, dst) }
	var primaryOK bool
	for _, path := range []struct {
		name string
		ip   netip.Addr
	}{{m.cfg.MLO, primary}, {m.cfg.Single, standby}} {
		ok, err := probe(path.name, path.ip)
		if err != nil || !ok && (path.name != m.cfg.MLO || requireHealthyPrimary) {
			return fmt.Errorf("initial %s service unavailable: %w", path.name, errors.Join(errors.New("baseline failed"), err))
		}
		if path.name == m.cfg.MLO {
			primaryOK = ok
		}
	}
	log := func(event string) { fmt.Fprintf(out, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), event) }
	var history serviceProbeWindow
	var timing wiredProbeTiming
	if !primaryOK {
		history.observe(false)
		log("standby_baseline_verified_primary_failed")
	} else {
		log("baseline_verified")
	}
	// Space samples by their start times. A TCP timeout already consumes
	// the interval; adding another idle wait extends a real outage. Reset
	// from each actual start so a slow probe never accumulates catch-up work.
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-m.wiredLoss:
			// A notification may be stale or may precede a route withdrawal.
			// Preserve the pending probe deadline and its failure history.
			if wired != nil && m.wiredCarrierDown() {
				if state, err := m.route(); err == nil && !state.hasManaged {
					log("wired_kernel_loss_hint_confirmed")
					return errWiredWithdrawalHint
				}
			}
			continue
		case <-timer.C:
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		timer.Reset(interval)
		var ok bool
		var err error
		if wired == nil {
			ok, err = probe(m.cfg.MLO, primary)
			if err != nil {
				return err
			}
			history.observe(ok)
		} else {
			budget := timing.budget(interval)
			result, err := wired(ctx, m.cfg.MLO, primary, dst, budget)
			if err != nil {
				return err
			}
			timing.observe(result, budget, &history)
		}
		standbyChecks := 1
		switch {
		case timing.provisionalStreak == 3:
			log("wired_primary_probe_streak_unconfirmed")
		case history.outage():
			log("primary_service_failed_three_times")
		case history.intermittent():
			log("primary_service_intermittent")
			standbyChecks = 2
		default:
			continue
		}
		for i := 0; i < standbyChecks; i++ {
			ok, err = probe(m.cfg.Single, standby)
			if err != nil {
				return err
			}
			if !ok {
				break
			}
		}
		if !ok {
			history = serviceProbeWindow{}
			timing = wiredProbeTiming{}
			continue
		}
		if err := m.owned(m.cfg.MLO); err != nil {
			return err
		}
		// The alternate path check may have taken long enough for the primary
		// to recover. Recheck the source-bound service and station identities
		// immediately before moving the dedicated address.
		ok, err = probe(m.cfg.MLO, primary)
		if err != nil {
			return err
		}
		if ok {
			if timing.provisionalStreak != 0 {
				// A full-budget success invalidates the provisional misses.
				// Relearn the RTT without shortening the next probe interval.
				history = serviceProbeWindow{}
				timing = wiredProbeTiming{}
				timer.Reset(interval)
			}
			history.observe(true)
			log("primary_service_recovered_before_move")
			continue
		}
		if err := associated(ctx, m.cfg); err != nil {
			return err
		}
		if err := m.owned(m.cfg.MLO); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return m.moveVerifiedService(ctx, dst, check, successLabel, log, false)
	}
}

// Both the normal service-failure path and a proven withdrawn primary require
// the same address announcement, source-bound payload check and rollback.
// SetPostMoveProof installs an optional read-only observer before RunService starts.
// The observer invalidates the prior generation and captures the interface at
// transaction entry. Its completion is called only after dedicated TCP service
// and exact kernel ownership are both verified on the new path.
func (m *Manager) SetPostMoveProof(f func(string, netip.Addr, netip.AddrPort) func()) { m.postMove = f }

func (m *Manager) moveVerifiedService(ctx context.Context, dst netip.AddrPort, check serviceCheck, successLabel string, log func(string), withdrawnPrimary bool) error {
	primary := netip.MustParsePrefix(m.cfg.Address).Addr()
	var complete func()
	if m.postMove != nil {
		complete = m.postMove(m.cfg.Single, primary, dst)
	}
	if _, err := m.reconcile(m.cfg.Single, withdrawnPrimary); err != nil {
		if !withdrawnPrimary && m.owned(m.cfg.Single) == nil {
			_, rollback := m.Reconcile(m.cfg.MLO)
			if rollback == nil {
				rollback = m.announceAddress(m.cfg.MLO)
			}
			return errors.Join(err, rollback)
		}
		return err
	}
	log("address_and_route_moved")
	var err error
	if err = m.announceAddress(m.cfg.Single); err != nil {
		log("fallback_address_announcement_failed")
	} else {
		for i := 0; i < 3; i++ {
			var ok bool
			ok, err = check(ctx, m.cfg.Single, primary, dst)
			if err != nil {
				break
			}
			if ok {
				if err = m.owned(m.cfg.Single); err == nil {
					if complete != nil {
						complete()
					}
					log(successLabel)
					return nil
				}
				break
			}
		}
	}
	if owns := m.owned(m.cfg.Single); owns != nil {
		return fmt.Errorf("post-move check failed; ownership changed: %w", owns)
	}
	if withdrawnPrimary {
		if rollbackErr := m.rollbackWithdrawnWired(); rollbackErr != nil {
			return errors.Join(errLostHostOwnership, err, rollbackErr)
		}
		return errors.Join(errors.New("post-move service verification failed; original address-only state restored"), err)
	}
	_, rollback := m.Reconcile(m.cfg.MLO)
	if rollback == nil {
		rollback = m.announceAddress(m.cfg.MLO)
	}
	return errors.Join(errors.New("post-move service verification failed"), err, rollback)
}
