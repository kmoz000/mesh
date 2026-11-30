//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"time"
)

// ServicePolicy opts one dedicated routed address into service-aware MLO
// recovery. PrimarySource is a separate, retained address on the MLD; without
// it a verified fallback is held until an operator explicitly changes policy.
type ServicePolicy struct {
	MarkedWiredReturn bool
	WiredPrimary      bool
	StandbySource     netip.Addr
	PrimarySource     netip.Addr
	Endpoint          netip.AddrPort
	SamePHY           *SamePHYProof
	PrimaryRepair     *PrimaryRepairProof
}

func (p ServicePolicy) Validate(cfg Config) error {
	primary := netip.MustParsePrefix(cfg.Address).Addr()
	if p.MarkedWiredReturn && (!p.WiredPrimary || !p.PrimarySource.IsValid()) {
		return errors.New("marked return probe requires wired service and independent primary source")
	}
	if p.WiredPrimary && (cfg.ServiceHost == "" || p.SamePHY != nil || p.PrimaryRepair != nil) {
		return errors.New("wired primary requires a dedicated service host route and cannot request radio repair or same-PHY operation")
	}
	if cfg.ServiceHost != "" && p.Endpoint.Addr().String() != cfg.ServiceHost {
		return errors.New("service endpoint must match the dedicated service host route")
	}
	if !p.StandbySource.Is4() || !p.Endpoint.Addr().Is4() || p.Endpoint.Port() == 0 ||
		!p.StandbySource.IsGlobalUnicast() || !p.Endpoint.Addr().IsGlobalUnicast() ||
		primary == p.StandbySource || primary == p.Endpoint.Addr() || p.StandbySource == p.Endpoint.Addr() {
		return errors.New("service route needs distinct IPv4 dedicated, standby-source and endpoint addresses")
	}
	if p.PrimarySource.IsValid() && (!p.PrimarySource.Is4() || !p.PrimarySource.IsGlobalUnicast() ||
		p.PrimarySource == primary || p.PrimarySource == p.StandbySource || p.PrimarySource == p.Endpoint.Addr()) {
		return errors.New("primary return source must be a distinct IPv4 address")
	}
	if p.PrimaryRepair != nil {
		if p.SamePHY != nil || !p.PrimarySource.IsValid() {
			return errors.New("primary MLD repair requires a disjoint fallback and independent primary source")
		}
		if err := p.PrimaryRepair.validate(cfg.MLO); err != nil {
			return err
		}
	}
	if p.SamePHY != nil {
		proof := p.SamePHY
		for _, value := range []string{proof.BSSID, proof.MLDAddress} {
			mac, err := net.ParseMAC(value)
			if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() != value {
				return errors.New("same-PHY service needs exact unicast AP identities")
			}
		}
		if proof.BSSID == proof.MLDAddress || proof.SSID == "" || len(proof.SSID) > 32 ||
			!filepath.IsAbs(proof.ControlSocket) || filepath.Base(proof.ControlSocket) != cfg.Single {
			return errors.New("same-PHY service needs a named standby SSID and private control socket")
		}
	}
	return nil
}

func waitService(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Pin both externally provisioned station devices while this worker holds the
// route. A deleted and recreated VIF can have the same name and address.
type stationDevice struct {
	index int
	mac   string
	phy   string
}

func readStationDevice(name string) (stationDevice, error) {
	dev, err := net.InterfaceByName(name)
	if err != nil {
		return stationDevice{}, err
	}
	if len(dev.HardwareAddr) != 6 {
		return stationDevice{}, fmt.Errorf("expected Ethernet-compatible station %s", name)
	}
	phy, err := stationPHY(name)
	return stationDevice{index: dev.Index, mac: dev.HardwareAddr.String(), phy: phy}, err
}

// RunService is the only route mutator while service mode is enabled. It runs
// off the packet loop, adopts the existing selected route on restart, and
// never tears down or changes a station profile. Cancellation is bounded by
// the Linux IP-command and TCP-dial timeouts.
func (m *Manager) RunService(ctx context.Context, p ServicePolicy, out io.Writer) error {
	if err := p.Validate(m.cfg); err != nil {
		return err
	}
	if p.WiredPrimary {
		verify, err := pinWiredServicePaths(m.cfg)
		if err != nil {
			return err
		}
		check := serviceCheck(tcpService)
		if p.MarkedWiredReturn {
			path, err := pinWiredProbe(ctx, m, p)
			if err != nil {
				return fmt.Errorf("pin independent return path: %w", err)
			}
			fmt.Fprintln(out, "wired_return_probe_path_pinned")
			check = func(ctx context.Context, iface string, src netip.Addr, dst netip.AddrPort) (bool, error) {
				if m.Selected() != m.cfg.Single || iface != m.cfg.MLO || src != p.PrimarySource || dst != p.Endpoint {
					return tcpService(ctx, iface, src, dst)
				}
				if err := verify(ctx, m.cfg); err != nil {
					return false, err
				}
				ok, err := tcpService(ctx, iface, src, dst)
				if err == nil {
					return ok, nil
				}
				ok, err = path.probe(ctx)
				if ok && err == nil {
					fmt.Fprintln(out, "marked_wired_return_tcp_verified")
				}
				return ok, err
			}
		}
		return m.runService(ctx, p, out, check, verify, verify, "service_verified_on_wireless_fallback", 250*time.Millisecond, 2*time.Second, 5*time.Second)
	}
	mlo, err := readStationDevice(m.cfg.MLO)
	if err != nil {
		return err
	}
	single, err := readStationDevice(m.cfg.Single)
	if err != nil {
		return err
	}
	var bootID string
	if p.PrimaryRepair != nil {
		bootID, err = readKernelBootID()
		if err != nil || bootID == "" {
			return errors.New("primary repair cannot pin kernel boot identity")
		}
	}
	verify := func(requirePrimary bool) func(context.Context, Config) error {
		return func(ctx context.Context, cfg Config) error {
			for _, station := range []struct {
				name     string
				expected stationDevice
			}{
				{cfg.MLO, mlo}, {cfg.Single, single},
			} {
				live, err := readStationDevice(station.name)
				if err != nil || live != station.expected {
					return fmt.Errorf("service route station %s changed", station.name)
				}
			}
			if p.SamePHY != nil {
				return verifySamePHY(ctx, cfg, *p.SamePHY, requirePrimary)
			}
			linkErr := verifyDisjointStations(ctx, cfg, !requirePrimary)
			if linkErr != nil && !(requirePrimary && errors.Is(linkErr, errStandbyDetached)) {
				return linkErr
			}
			if requirePrimary && p.PrimaryRepair != nil {
				if err := verifyPrimaryRepairIdentity(ctx, cfg.MLO, mlo, *p.PrimaryRepair); err != nil {
					return err
				}
			}
			return linkErr
		}
	}
	label := "service_verified_on_disjoint_fallback"
	if p.SamePHY != nil {
		label = "service_verified_on_same_phy_fallback"
	}
	var repair serviceRepair
	if p.PrimaryRepair != nil {
		var previousTarget string
		repair = func(ctx context.Context) (bool, string, error) {
			var attempted bool
			var target string
			err := m.reassociatePrimary(ctx, p, mlo, single, tcpService, verify(false), bootID, previousTarget, &attempted, &target)
			if attempted {
				previousTarget = target
			}
			return attempted, target, err
		}
	}
	return m.runServiceWithRepair(ctx, p, out, tcpService, verify(true), verify(false), repair, label, 250*time.Millisecond, 2*time.Second, 5*time.Second)
}

type serviceRepair func(context.Context) (attempted bool, target string, err error)

func (m *Manager) runService(ctx context.Context, p ServicePolicy, out io.Writer, check serviceCheck,
	associated, standby func(context.Context, Config) error, label string, probeInterval, retryInterval, returnHold time.Duration) error {
	return m.runServiceWithRepair(ctx, p, out, check, associated, standby, nil, label, probeInterval, retryInterval, returnHold)
}

func (m *Manager) runServiceWithRepair(ctx context.Context, p ServicePolicy, out io.Writer, check serviceCheck,
	associated, standby func(context.Context, Config) error, repair serviceRepair, label string, probeInterval, retryInterval, returnHold time.Duration) error {
	if err := p.Validate(m.cfg); err != nil {
		return err
	}
	log := func(event string) { fmt.Fprintf(out, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), event) }
	var wired timedServiceCheck
	if p.WiredPrimary {
		wired = timedTCPService
	}
	var fallbackAt time.Time
	var lastError time.Time
	var lastRepair time.Time
	primaryFailures := 0
	standbyFailures := 0
	repairAttempts := 0
	for ctx.Err() == nil {
		owner, err := m.InspectOwner()
		if errors.Is(err, errPartialOwnership) && p.WiredPrimary && m.cfg.WiredPrimary && m.Selected() == m.cfg.MLO {
			handled, recoveryErr := m.recoverWithdrawnWired(ctx, p, check, standby, label, log)
			if errors.Is(recoveryErr, errLostHostOwnership) {
				return recoveryErr
			}
			if handled {
				if recoveryErr == nil {
					fallbackAt = time.Now()
					continue
				}
				err = recoveryErr
				goto retry
			}
		}
		if err != nil {
			return err // a partial cold start or foreign owner is never adopted
		}
		if owner == "" {
			return errors.New("dedicated service route disappeared; refusing to initialize an unowned path")
		}
		if owner == m.cfg.MLO {
			fallbackAt = time.Time{}
			primaryFailures = 0
			standbyFailures = 0
			repairAttempts = 0
			err = standby(ctx, m.cfg)
			if err == nil {
				err = m.recoverServiceWithBaseline(ctx, p.StandbySource, p.Endpoint, out, check, standby, probeInterval, label, false, wired)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil && m.cfg.WiredPrimary && p.WiredPrimary {
				if moved, recoveryErr := m.recoverWithdrawnWired(ctx, p, check, standby, label, log); moved || recoveryErr != nil {
					err = recoveryErr
				}
			}
			if errors.Is(err, errLostHostOwnership) {
				return err
			}
			// A failed transaction can leave an owned fallback without service proof.
			if m.owned(m.cfg.Single) == nil {
				fallbackAt = time.Now()
				if err != nil {
					log("fallback_owned_service_unverified: " + err.Error())
				} else {
					log("verified_fallback_held")
				}
				continue
			}
		} else {
			if fallbackAt.IsZero() {
				fallbackAt = time.Now()
			}
			var standbyOK bool
			err = standby(ctx, m.cfg)
			switch {
			case errors.Is(err, errStandbyDetached):
				// No source-bound dial is possible. The exact station still
				// owns the service address and the independently checked primary
				// can become the return path after sustained association loss.
				err = nil
			case err == nil:
				standbyOK, err = check(ctx, m.cfg.Single, netip.MustParsePrefix(m.cfg.Address).Addr(), p.Endpoint)
			}
			if err != nil {
				standbyFailures = 0
				primaryFailures = 0
				goto retry
			}
			if !standbyOK {
				primaryFailures = 0
				standbyFailures++
				err = errors.New("selected fallback service unavailable")
				if standbyFailures >= 3 && p.PrimarySource.IsValid() {
					// A second forwarding outage may leave the primary as the
					// only path. Use its independent probes and existing ownership
					// checks. Reassociation requires a working fallback.
					err = m.returnService(ctx, p.PrimarySource, p.Endpoint, check, associated, out)
					if err == nil {
						log("primary_service_restored_after_fallback_loss")
						continue
					}
				}
				goto retry
			}
			standbyFailures = 0
			if p.PrimarySource.IsValid() && time.Since(fallbackAt) >= returnHold {
				if repair != nil {
					var primaryOK bool
					primaryOK, err = check(ctx, m.cfg.MLO, p.PrimarySource, p.Endpoint)
					if err != nil {
						primaryFailures = 0
					} else if primaryOK {
						primaryFailures = 0
					} else if err == nil {
						primaryFailures++
						if primaryFailures >= 3 && repairAttempts < 2 &&
							(lastRepair.IsZero() || time.Since(lastRepair) >= 30*time.Second) {
							var attempted bool
							var target string
							attempted, target, err = repair(ctx)
							if attempted {
								lastRepair = time.Now()
								repairAttempts++
								log("primary_mld_directed_roam_attempted bssid=" + target)
							}
							if err == nil {
								log("primary_mld_directed_roam_acknowledged bssid=" + target)
							}
						}
					}
					if err != nil || !primaryOK {
						goto retry
					}
				}
				err = m.returnService(ctx, p.PrimarySource, p.Endpoint, check, associated, out)
				if err == nil {
					fallbackAt = time.Time{}
					continue
				}
			}
		}
	retry:
		if err != nil && (lastError.IsZero() || time.Since(lastError) >= 10*time.Second) {
			lastError = time.Now()
			log("service_route_observation_error: " + err.Error())
		}
		if err := waitService(ctx, retryInterval); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (m *Manager) returnService(ctx context.Context, source netip.Addr, dst netip.AddrPort, check serviceCheck, associated func(context.Context, Config) error, out io.Writer) error {
	if err := m.owned(m.cfg.Single); err != nil {
		return err
	}
	owners, err := m.ops.AddressOwners(source.String())
	if err != nil || len(owners) != 1 || owners[0] != m.cfg.MLO {
		return errors.New("independent return source is not exclusively on the primary")
	}
	if err := associated(ctx, m.cfg); err != nil && !errors.Is(err, errStandbyDetached) {
		return err
	}
	for i := 0; i < 3; i++ {
		ok, err := check(ctx, m.cfg.MLO, source, dst)
		if err != nil || !ok {
			return fmt.Errorf("independent primary return service not verified: %w", errors.Join(errors.New("probe failed"), err))
		}
		if i < 2 {
			if err := waitService(ctx, 250*time.Millisecond); err != nil {
				return err
			}
		}
	}
	owners, err = m.ops.AddressOwners(source.String())
	if err != nil || len(owners) != 1 || owners[0] != m.cfg.MLO {
		return errors.New("independent primary return source changed before promotion")
	}
	if err := m.owned(m.cfg.Single); err != nil {
		return err
	}
	if err := associated(ctx, m.cfg); err != nil && !errors.Is(err, errStandbyDetached) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := m.Reconcile(m.cfg.MLO); err != nil {
		// Reconcile can report an error after a kernel mutation. Restore only if
		// the complete MLO address and managed route are still exclusively ours.
		if m.owned(m.cfg.MLO) == nil {
			_, rollback := m.Reconcile(m.cfg.Single)
			if rollback == nil {
				rollback = m.announceAddress(m.cfg.Single)
			}
			return errors.Join(err, rollback)
		}
		return err
	}
	if err := m.announceAddress(m.cfg.MLO); err != nil {
		if owns := m.owned(m.cfg.MLO); owns != nil {
			return errors.Join(err, owns)
		}
		_, rollback := m.Reconcile(m.cfg.Single)
		if rollback == nil {
			rollback = m.announceAddress(m.cfg.Single)
		}
		return errors.Join(err, rollback)
	}
	for i := 0; i < 3; i++ {
		ok, err := check(ctx, m.cfg.MLO, netip.MustParsePrefix(m.cfg.Address).Addr(), dst)
		if err == nil && ok && m.owned(m.cfg.MLO) == nil {
			fmt.Fprintf(out, "%s primary_service_verified_after_return\n", time.Now().UTC().Format(time.RFC3339Nano))
			return nil
		}
	}
	if err := m.owned(m.cfg.MLO); err != nil {
		return fmt.Errorf("primary service failed after return; ownership changed, refusing rollback: %w", err)
	}
	_, rollback := m.Reconcile(m.cfg.Single)
	if rollback != nil {
		return errors.Join(errors.New("primary service failed after return"), rollback)
	}
	if err := m.announceAddress(m.cfg.Single); err != nil {
		return errors.Join(errors.New("primary service failed after return"), err)
	}
	ok, err := check(ctx, m.cfg.Single, netip.MustParsePrefix(m.cfg.Address).Addr(), dst)
	if err != nil || !ok || m.owned(m.cfg.Single) != nil {
		return errors.Join(errors.New("fallback restored but forwarding unverified"), err)
	}
	return errors.New("primary service failed after return; verified fallback restored")
}
