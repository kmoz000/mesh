//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/wmproto"
)

// parentTrialRuntimeConfig is an explicit hardware-qualification envelope.
// The target identity and root probe are independent of a controller command.
// No worker is installed unless Enabled and every required witness is present.
type parentTrialRuntimeConfig struct {
	Journal        *backhaul.ParentActionJournal
	Enabled        bool
	ProtocolV3     bool
	TargetNode     wmproto.NodeID
	TargetBSSID    [6]byte
	DynamicTargets bool
	RootIP         string
	SourceIP       string
	DiscoverSource bool
	OwnerMarker    string
	Measure        parentTrialMeasureConfig
}

// An optional, explicit endpoint for a source-bound service comparison. A
// missing endpoint keeps legacy recovery trials unchanged; enabling it adds a
// measured-improvement gate before the target association can be committed.
type parentTrialMeasureConfig struct {
	BudgetMS    int
	Enabled     bool
	Destination string
	Port        uint16
	Resource    string
	Bytes       uint32
}

// Log the actual bidirectional measurements behind an opt-in trial. A zero
// or unavailable sample remains an error for the improvement policy.
type parentTrialServiceSampler struct {
	sampler backhaul.ParentServiceSampler
	id      uint64
	target  [6]byte
}

func (s parentTrialServiceSampler) Sample(ctx context.Context, a backhaul.ParentAssociation) (backhaul.PathServiceSample, error) {
	m, err := s.sampler.Sample(ctx, a)
	stage := "baseline"
	if a.BSSID == s.target {
		stage = "candidate"
	}
	if err == nil {
		fmt.Printf("parent-service: id=%d stage=%s bssid=%x upload_bps=%d download_bps=%d connect_us=%d upload_connect_us=%d\n",
			s.id, stage, a.BSSID, m.UploadBps, m.DownloadBps, m.RTT.Microseconds(), m.UploadConnect.Microseconds())
	} else {
		fmt.Printf("parent-service: id=%d stage=%s bssid=%x unavailable\n", s.id, stage, a.BSSID)
	}
	return m, err
}

// A service baseline can last several seconds. Recheck the exact scan cache
// after it completes so a candidate that aged out during measurement cannot
// be joined on stale capability or security evidence.
type measuredRuntimeImprovement struct {
	inner  *backhaul.MeasuredParentImprovement
	link   *backhaul.Link
	cfg    backhaul.Config
	target wmproto.PathDirective
}

func (m *measuredRuntimeImprovement) Baseline(ctx context.Context,
	a backhaul.ParentAssociation) error {
	if m == nil || m.inner == nil {
		return backhaul.ErrParentTrialInvalid
	}
	if err := m.inner.Baseline(ctx, a); err != nil {
		return err
	}
	if !confirmTrialCandidate(ctx, m.link, m.cfg, m.target) {
		return backhaul.ErrParentTrialInvalid
	}
	return nil
}

func (m *measuredRuntimeImprovement) Improved(ctx context.Context,
	a backhaul.ParentAssociation) error {
	if m == nil || m.inner == nil {
		return backhaul.ErrParentTrialInvalid
	}
	return m.inner.Improved(ctx, a)
}

func newRuntimeParentTrialWorker(cfg parentTrialRuntimeConfig, manager *backhaulManager) (*agent.PathTrialWorker, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if !cfg.ProtocolV3 || manager == nil || !manager.wanted() ||
		manager.cfg.Phy < 0 || manager.cfg.Phy > 255 ||
		(cfg.DynamicTargets && (cfg.TargetNode != (wmproto.NodeID{}) || cfg.TargetBSSID != ([6]byte{}))) ||
		(!cfg.DynamicTargets && (cfg.TargetNode == (wmproto.NodeID{}) ||
			cfg.TargetBSSID == ([6]byte{}) || cfg.TargetBSSID[0]&1 != 0)) {
		return nil, errors.New("parent trial: missing qualified v3 single-link target")
	}
	if _, ok := configuredParentTrialSecurity(manager.cfg); !ok {
		return nil, errors.New("parent trial: no executable configured security profile")
	}
	if err := cfg.validateProbeConfig(manager.cfg.IfName); err != nil {
		return nil, err
	}
	run := func(d wmproto.PathDirective, current [6]byte) wmproto.PathOutcome {
		return runRuntimeParentTrial(manager, cfg, current, d)
	}
	w := agent.NewQualifiedPathTrialWorker(run)
	return w, nil
}

func (cfg parentTrialRuntimeConfig) validateProbeConfig(ifname string) error {
	root, err := netip.ParseAddr(cfg.RootIP)
	if err != nil {
		return err
	}
	var source netip.Addr
	if cfg.DiscoverSource {
		if cfg.SourceIP != "" || !validDiscoveryPath(root, ifname) {
			return errors.New("parent trial: source discovery needs an explicit IPv4 root, a station and no fixed source")
		}
	} else {
		v, err := backhaul.NewLinuxParentForwardVerifier(cfg.SourceIP, cfg.RootIP)
		if err != nil {
			return fmt.Errorf("parent trial: source/root probe: %w", err)
		}
		source = v.Source
	}
	m := cfg.Measure
	if m.BudgetMS < 0 || m.BudgetMS > 998 || m.BudgetMS > 0 && !m.Enabled {
		return errors.New("parent service connect budget requires measurement and must be 1–998ms, or 0 to disable")
	}
	if m.Enabled {
		dst, err := netip.ParseAddr(m.Destination)
		if err != nil || dst.Is4() != root.Is4() || dst == source ||
			!backhaul.ValidParentSampleEndpoint(dst, ifname, m.Port, m.Resource, m.Bytes) {
			return errors.New("parent trial: invalid measurement endpoint")
		}
	}
	return nil
}

// Resolve again before a directive and pin the returned source for the whole
// trial, including both forwarding checks and the optional service comparison.
func (cfg parentTrialRuntimeConfig) forwardVerifier(ifname string) (backhaul.LinuxParentForwardVerifier, error) {
	source := cfg.SourceIP
	if cfg.DiscoverSource {
		var err error
		source, err = discoverParentSource(context.Background(), cfg.RootIP, ifname, liveParentSourceProbe())
		if err != nil {
			return backhaul.LinuxParentForwardVerifier{}, err
		}
	}
	v, err := backhaul.NewLinuxParentForwardVerifier(source, cfg.RootIP)
	if err == nil && cfg.Measure.Enabled {
		dst, _ := netip.ParseAddr(cfg.Measure.Destination)
		if v.Source == dst {
			return backhaul.LinuxParentForwardVerifier{}, errors.New("parent trial: measurement endpoint is local")
		}
	}
	return v, err
}

// startParentReadinessWorker keeps control-socket reads, route inspection and
// ICMP off the authenticated packet loop. Readiness expires after four seconds
// unless a new exact local proof refreshes it.
func startParentReadinessWorker(w *agent.PathTrialWorker, cfg parentTrialRuntimeConfig,
	manager *backhaulManager, cache *pathTelemetryCache) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var discovery parentDiscovery
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			ready, candidate := runtimeParentReadiness(cfg, manager, &discovery)
			if cache != nil {
				cache.mu.Lock()
				cache.readyCandidate = candidate
				cache.mu.Unlock()
			}
			w.SetReadiness(ready)
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { close(stop); <-done }
}

func runtimeParentReadiness(cfg parentTrialRuntimeConfig, manager *backhaulManager, discovery *parentDiscovery) (pathtelemetry.TrialReadiness, cachedCandidate) {
	var absent pathtelemetry.TrialReadiness
	// A failed readiness prerequisite breaks the sequence, even if the next
	// iteration returns to the same parent.
	prior := discovery.slow
	discovery.slow = slowConnectWindow{}
	if manager == nil || !cfg.Enabled {
		return absent, cachedCandidate{}
	}
	link := manager.readyParentTrialLink()
	if link == nil && cfg.OwnerMarker != "" {
		if manager.claimAdoptedParentProfile(backhaul.BackhaulOwnerMarkerProof{Path: cfg.OwnerMarker}) == nil {
			link = manager.readyParentTrialLink()
		}
	}
	if link == nil {
		return absent, cachedCandidate{}
	}
	manager.mu.Lock()
	linkCfg := manager.cfg
	manager.mu.Unlock()
	required, ok := configuredParentTrialSecurity(linkCfg)
	if !ok {
		return absent, cachedCandidate{}
	}
	current, err := link.CurrentParentAssociation()
	if err != nil || (!cfg.DynamicTargets && current.BSSID == cfg.TargetBSSID) || current.SSID != linkCfg.SSID {
		return absent, cachedCandidate{}
	}
	forward, err := cfg.forwardVerifier(linkCfg.IfName)
	if err != nil {
		return absent, cachedCandidate{}
	}
	guard := backhaul.LinuxParentNetworkGuard{}
	state, err := guard.Capture(linkCfg.IfName)
	if err != nil || !parentSourcePresent(state, forward.Source) {
		return absent, cachedCandidate{}
	}
	forward.BridgeMaster = state.BridgeMaster
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	err = forward.Verify(ctx, linkCfg.IfName, current)
	cancel()
	if err != nil {
		return absent, cachedCandidate{}
	}
	if cfg.Measure.BudgetMS > 0 && time.Since(discovery.lastServiceProbe) >= time.Second {
		discovery.lastServiceProbe = time.Now()
		destination, err := netip.ParseAddr(cfg.Measure.Destination)
		if err == nil {
			path := parentServicePath{link: link, association: current, source: forward.Source, destination: netip.AddrPortFrom(destination, cfg.Measure.Port), bridge: state.BridgeMaster}
			prior.sample(manager, path, cfg.Measure, linkCfg.IfName)
			discovery.slow = prior
		}
	}
	candidates, err := link.CachedCandidates(linkCfg.SSID, 3*time.Second)
	if err != nil {
		return absent, cachedCandidate{}
	}
	candidates, err = backhaul.CompatibleParentCandidates(linkCfg.Phy, candidates)
	if err != nil {
		return absent, cachedCandidate{}
	}
	now := time.Now()
	var target pathtelemetry.Candidate
	if cfg.DynamicTargets {
		// The controller can know that a weaker BSSID is the shorter verified
		// rootward path, but readiness names one exact BSSID per Report. Cycle
		// eligible scan entries so a stronger, unowned or longer-path AP
		// cannot hide that better candidate indefinitely.
		target, ok = selectRuntimeParentCandidateNext(candidates, uint8(linkCfg.Phy),
			current, required, discovery.lastReadyBSSID, now)
	} else {
		target, ok = selectRuntimeParentCandidate(candidates, uint8(linkCfg.Phy),
			current, required, cfg.TargetBSSID, false, now)
	}
	if ok {
		for _, raw := range candidates {
			if raw.BSSID == target.BSSID && raw.FrequencyMHz == int(target.FrequencyMHz) {
				if cfg.DynamicTargets {
					discovery.lastReadyBSSID = target.BSSID
				}
				return pathtelemetry.TrialReadiness{Present: true, Radio: target.Radio,
					CurrentBSSID: current.BSSID, TargetBSSID: target.BSSID, FrequencyMHz: target.FrequencyMHz,
					ServiceMeasureReady: cfg.Measure.Enabled, SlowService: discovery.slow.evidence(time.Now())}, cachedCandidate{radio: target.Radio, candidate: raw}
			}
		}
	}
	if cfg.DynamicTargets {
		discovery.refresh(manager, link, int(current.FrequencyMHz), linkCfg.Phy, time.Now())
	}
	return absent, cachedCandidate{}
}

// The readiness worker owns this cursor. Report-only nodes never scan. On
// cache misses, scan one channel at a time and leave forwarding intervals
// between scans. The driver supplies channels for dedicated station radios.
type parentDiscovery struct {
	lastServiceProbe time.Time
	slow             slowConnectWindow
	next             time.Time
	cursor           int
	currentTurn      bool
	lastReadyBSSID   [6]byte
}

func (d *parentDiscovery) refresh(manager *backhaulManager, expected *backhaul.Link, current, phy int, now time.Time) {
	if now.Before(d.next) {
		return
	}
	link, err := manager.beginParentTrial()
	if err != nil {
		return
	}
	defer manager.endParentTrial()
	if link != expected {
		return
	}
	d.next = now.Add(10 * time.Second)
	frequency := current
	shared, err := link.ParentScanShared()
	if err != nil {
		return
	}
	if !shared {
		prober, err := radio.NewLinuxProber("/")
		if err != nil {
			return
		}
		defer prober.Close()
		caps, err := prober.Probe()
		if err != nil {
			return
		}
		for _, r := range caps.Radios {
			if int(r.Index) == phy {
				frequency = d.nextFrequency(current, r.Channels)
				break
			}
		}
	}
	// A rejected or busy scan stays rate-limited. Only a subsequent actual
	// BSS readback can cause readiness to be published.
	_ = link.ScanParentChannel(frequency)
}

func (d *parentDiscovery) nextFrequency(current int, channels []radio.Channel) int {
	available := make([]int, 0, len(channels))
	for _, ch := range channels {
		if !ch.Disabled && ch.Freq >= 2400 && ch.Freq <= 7125 && int(ch.Freq) != current {
			available = append(available, int(ch.Freq))
		}
	}
	slices.Sort(available)
	available = slices.Compact(available)
	if len(available) == 0 {
		return current
	}
	d.currentTurn = !d.currentTurn
	if d.currentTurn {
		return current
	}
	frequency := available[d.cursor%len(available)]
	d.cursor = (d.cursor + 1) % len(available)
	return frequency
}

// A dynamic trial advertises only one exact BSS at a time. The controller must
// still prove its parent NodeID and AP ownership independently. Duplicate
// scan entries for the selected BSSID are ambiguous and cannot be advertised.
func selectRuntimeParentCandidate(candidates []backhaul.Candidate, radio uint8,
	current backhaul.ParentAssociation, required pathtelemetry.Security,
	fixed [6]byte, dynamic bool, now time.Time) (pathtelemetry.Candidate, bool) {
	valid := eligibleRuntimeParentCandidates(candidates, radio, current, required, fixed, dynamic, now)
	var best pathtelemetry.Candidate
	for _, c := range valid {
		if best == (pathtelemetry.Candidate{}) || c.SignalDBm > best.SignalDBm ||
			(c.SignalDBm == best.SignalDBm && (c.AgeMS < best.AgeMS ||
				(c.AgeMS == best.AgeMS && bytes.Compare(c.BSSID[:], best.BSSID[:]) < 0))) {
			best = c
		}
	}
	return best, best != (pathtelemetry.Candidate{})
}

// The first dynamic report retains the strongest-BSS behavior. Later reports
// advance lexicographically from the last actually advertised BSSID, wrapping
// at the end. This cursor has bounded state, remains fair when signal rankings
// jitter, and never changes the fixed-target trial path.
func selectRuntimeParentCandidateNext(candidates []backhaul.Candidate, radio uint8,
	current backhaul.ParentAssociation, required pathtelemetry.Security,
	last [6]byte, now time.Time) (pathtelemetry.Candidate, bool) {
	if last == ([6]byte{}) {
		return selectRuntimeParentCandidate(candidates, radio, current, required, [6]byte{}, true, now)
	}
	valid := eligibleRuntimeParentCandidates(candidates, radio, current, required, [6]byte{}, true, now)
	if len(valid) == 0 {
		return pathtelemetry.Candidate{}, false
	}
	sort.Slice(valid, func(i, j int) bool { return bytes.Compare(valid[i].BSSID[:], valid[j].BSSID[:]) < 0 })
	for _, c := range valid {
		if bytes.Compare(c.BSSID[:], last[:]) > 0 {
			return c, true
		}
	}
	return valid[0], true
}

func eligibleRuntimeParentCandidates(candidates []backhaul.Candidate, radio uint8,
	current backhaul.ParentAssociation, required pathtelemetry.Security,
	fixed [6]byte, dynamic bool, now time.Time) []pathtelemetry.Candidate {
	counts := make(map[[6]byte]int, len(candidates))
	valid := make([]pathtelemetry.Candidate, 0, len(candidates))
	for _, raw := range candidates {
		c, ok := pathtelemetry.CandidateFromCache(raw, radio, now)
		if !ok || c.BSSID == current.BSSID || c.SSID != current.SSID || c.AgeMS > 3000 ||
			!candidateSupportsTrialSecurity(c.Security, required) ||
			(!dynamic && c.BSSID != fixed) {
			continue
		}
		counts[c.BSSID]++
		valid = append(valid, c)
	}
	out := valid[:0]
	for _, c := range valid {
		if counts[c.BSSID] != 1 {
			continue
		}
		out = append(out, c)
	}
	return out
}

func runRuntimeParentTrial(manager *backhaulManager, cfg parentTrialRuntimeConfig,
	expectedCurrent [6]byte, d wmproto.PathDirective) wmproto.PathOutcome {
	reject := func(stage string) wmproto.PathOutcome {
		fmt.Printf("parent-trial: rejected id=%d stage=%s\n", d.ID, stage)
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRejected}
	}
	if d.ID == 0 || expectedCurrent == ([6]byte{}) || expectedCurrent == d.TargetBSSID ||
		d.TargetNode == (wmproto.NodeID{}) || d.TargetBSSID == ([6]byte{}) || d.TargetBSSID[0]&1 != 0 ||
		(!cfg.DynamicTargets && (d.TargetNode != cfg.TargetNode || d.TargetBSSID != cfg.TargetBSSID)) ||
		int(d.Radio) != manager.cfg.Phy || d.FrequencyMHz < 2400 || d.FrequencyMHz > 7125 ||
		d.TrialSeconds == 0 || d.TrialSeconds > wmproto.MaxPathTrialSeconds {
		return reject("directive")
	}
	link, err := manager.beginParentTrial()
	if err != nil && cfg.OwnerMarker != "" {
		// The marker must be staged separately, root-owned, exact and recent.
		// A platform STA is never silently promoted to vdev teardown ownership.
		if manager.claimAdoptedParentProfile(backhaul.BackhaulOwnerMarkerProof{Path: cfg.OwnerMarker}) == nil {
			link, err = manager.beginParentTrial()
		}
	}
	if err != nil {
		return reject("station_ownership")
	}
	release := true
	defer func() {
		if release {
			manager.endParentTrial()
		}
	}()
	forward, err := cfg.forwardVerifier(manager.cfg.IfName)
	if err != nil {
		return reject("source_path")
	}
	if backhaul.CheckAPChannel(manager.cfg.Phy, int(d.FrequencyMHz)) != nil {
		return reject("radio_channel")
	}
	// A valid scan from the readiness report can expire in transit.
	// Refresh only the instructed channel before any association change.
	if !confirmTrialCandidate(context.Background(), link, manager.cfg, d) {
		return reject("target_readback")
	}
	guard := backhaul.LinuxParentNetworkGuard{}
	state, err := guard.Capture(manager.cfg.IfName)
	if err != nil || !parentSourcePresent(state, forward.Source) {
		return reject("source_interface")
	}
	forward.BridgeMaster = state.BridgeMaster
	priorBSSID, priorFreq := manager.cfg.BSSID, manager.cfg.ScanFreqMHz
	targetBSSID := fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
		d.TargetBSSID[0], d.TargetBSSID[1], d.TargetBSSID[2],
		d.TargetBSSID[3], d.TargetBSSID[4], d.TargetBSSID[5])
	trial, err := backhaul.NewOwnedLinkParentTrial(link, guard, forward,
		func(from, to *backhaul.Link) error {
			if from == link {
				return manager.promoteParentTrial(from, to, targetBSSID, int(d.FrequencyMHz))
			}
			return manager.promoteParentTrial(from, to, priorBSSID, priorFreq)
		})
	if err != nil {
		return reject("trial_setup")
	}
	var improvement backhaul.ParentTrialImprovement
	if cfg.Measure.Enabled {
		sampler, err := backhaul.NewLinuxParentServiceSampler(forward.Source.String(), cfg.Measure.Destination,
			manager.cfg.IfName, cfg.Measure.Port, cfg.Measure.Resource, cfg.Measure.Bytes, trial.ObserveForSample)
		if err != nil {
			return reject("service_sampler")
		}
		improvement = &measuredRuntimeImprovement{inner: &backhaul.MeasuredParentImprovement{
			Sampler: parentTrialServiceSampler{sampler: sampler, id: d.ID, target: d.TargetBSSID}},
			link: link, cfg: manager.cfg, target: d}
	}
	trial.RequireDetachedRollback(time.Duration(d.TrialSeconds) * time.Second)
	trial.RequireOldBSSID(expectedCurrent)
	snap, err := trial.Snapshot()
	if err != nil || snap.Association.BSSID != expectedCurrent || snap.Association.SSID != manager.cfg.SSID ||
		snap.Association.BSSID == d.TargetBSSID || !parentSourcePresent(snap.Network, forward.Source) {
		return reject("source_association")
	}
	// Probe the existing routed path before altering association. The trial
	// then probes the same root from the same source after target association.
	preCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	err = forward.Verify(preCtx, manager.cfg.IfName, snap.Association)
	cancel()
	if err != nil {
		return reject("source_forwarding")
	}
	ops := cfg.Journal.ObserveOps(trial, d.ID, d.Radio, manager.cfg.IfName)
	result := backhaul.RunParentTrial(ops, backhaul.ParentTrialTarget{
		Association: backhaul.ParentAssociation{BSSID: d.TargetBSSID,
			SSID: manager.cfg.SSID, FrequencyMHz: d.FrequencyMHz},
		Deadline:    time.Duration(d.TrialSeconds) * time.Second,
		Improvement: improvement})
	if result.Applied {
		trial.FinishApplied()
		trial.DisarmDetachedRollback()
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeApplied,
			ObservedBSSID: result.ObservedBSSID}
	}
	if result.Restored {
		trial.DisarmDetachedRollback()
		return wmproto.PathOutcome{ID: d.ID, Status: wmproto.PathOutcomeRolledBack,
			ObservedBSSID: result.ObservedBSSID}
	}
	if result.RollbackError != nil || trial.DetachedRollbackArmed() {
		// Preserve the exclusion gate so the self-heal worker cannot tear
		// down an interface whose rollback ownership is unresolved. The
		// detached process remains armed to retry at its own deadline.
		release = false
	}
	return reject("transaction")
}

// Refresh the instructed frequency when an earlier scan has expired. The
// directive handoff and the service baseline can each outlast that scan.
func confirmTrialCandidate(ctx context.Context, link *backhaul.Link, cfg backhaul.Config, target wmproto.PathDirective) bool {
	if freshExactParentCandidate(link, cfg, target) {
		return true
	}
	if ctx.Err() != nil || link.ScanParentChannel(int(target.FrequencyMHz)) != nil {
		return false
	}
	wait, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-wait.Done():
			return false
		case <-ticker.C:
			if freshExactParentCandidate(link, cfg, target) {
				return true
			}
		}
	}
}

type parentCandidateReader interface {
	CachedCandidates(string, time.Duration) ([]backhaul.Candidate, error)
	CurrentParentAssociation() (backhaul.ParentAssociation, error)
}

func freshExactParentCandidate(link parentCandidateReader, cfg backhaul.Config, d wmproto.PathDirective) bool {
	required, ok := configuredParentTrialSecurity(cfg)
	if link == nil || !ok {
		return false
	}
	candidates, err := link.CachedCandidates(cfg.SSID, 3*time.Second)
	if err != nil {
		return false
	}
	current, err := link.CurrentParentAssociation()
	if err != nil {
		return false
	}
	c, ok := selectRuntimeParentCandidate(candidates, d.Radio, current, required,
		d.TargetBSSID, false, time.Now())
	return ok && c.FrequencyMHz == d.FrequencyMHz && c.SSID == cfg.SSID
}

// The current backhaul configuration can build only a WPA3-SAE profile with
// required PMF. Its RF generation, band and width are discovered separately;
// none changes the authentication requirement or permits a downgrade.
func configuredParentTrialSecurity(cfg backhaul.Config) (pathtelemetry.Security, bool) {
	if cfg.SSID == "" || cfg.SAEPassword == "" {
		return pathtelemetry.Security{}, false
	}
	return pathtelemetry.Security{AKM: pathtelemetry.AKMSAE, AKMKnown: true,
		PMF: 2, PMFKnown: true}, true
}

func candidateSupportsTrialSecurity(advertised, required pathtelemetry.Security) bool {
	return required.AKMKnown && required.PMFKnown && required.AKM != 0 &&
		advertised.AKMKnown && advertised.AKM&required.AKM == required.AKM &&
		advertised.PMFKnown && advertised.PMF >= required.PMF
}

func parentSourcePresent(state backhaul.ParentNetworkState, source netip.Addr) bool {
	if !source.IsValid() {
		return false
	}
	for _, raw := range append(append([]string(nil), state.Addresses...), state.MasterAddresses...) {
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Addr() == source {
			return true
		}
	}
	return false
}
