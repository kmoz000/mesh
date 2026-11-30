//go:build linux

package backhaul

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"wantasticmesh/internal/hostapd"
)

// ParentNetworkGuard reads and restores only the daemon's own forwarding
// ownership. A parent switch itself changes no address, route or bridge port.
type ParentNetworkGuard interface {
	Capture(ifname string) (ParentNetworkState, error)
	Verify(ParentNetworkState) error
	Restore(ParentNetworkState) error
}

// ParentForwardVerifier must test actual traffic from the retained backhaul
// source address through the target path. Association alone cannot commit.
type ParentForwardVerifier interface {
	Verify(context.Context, string, ParentAssociation) error
}

// OwnedLinkParentTrial uses a temporary supplicant network profile. The old
// profile is preserved unchanged until the trial has committed or rolled back.
// Only a link created by Form has a known network ID and may use this backend.
// The manager must exclude its self-heal worker for the whole transaction.
type OwnedLinkParentTrial struct {
	link              *Link
	network           ParentNetworkGuard
	forward           ParentForwardVerifier
	promote           func(oldLink, newLink *Link) error
	mu                sync.Mutex
	oldID             string
	targetID          string
	oldConfig         Config
	oldNetwork        ParentNetworkState
	targetAssociation ParentAssociation
	oldAssociation    ParentAssociation
	expectedOldBSSID  [6]byte
	guardDeadline     time.Duration
	detachedGuard     *DetachedParentGuard
	newLink           *Link
	promoted          bool
}

func NewOwnedLinkParentTrial(l *Link, network ParentNetworkGuard, forward ParentForwardVerifier,
	promote func(oldLink, newLink *Link) error) (*OwnedLinkParentTrial, error) {
	if l == nil || l.netID == "" || !l.attached() || l.cfg.SSID == "" || l.cfg.SAEPassword == "" ||
		network == nil || forward == nil || promote == nil {
		return nil, ErrParentTrialInvalid
	}
	return &OwnedLinkParentTrial{link: l, network: network, forward: forward, promote: promote}, nil
}

func (o *OwnedLinkParentTrial) Snapshot() (ParentTrialSnapshot, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.targetID != "" || o.link == nil || o.link.netID == "" {
		return ParentTrialSnapshot{}, ErrParentTrialInvalid
	}
	association, id, err := o.observe()
	if err != nil || id != o.link.netID || association.SSID != o.link.cfg.SSID ||
		o.expectedOldBSSID != ([6]byte{}) && association.BSSID != o.expectedOldBSSID {
		return ParentTrialSnapshot{}, ErrParentTrialInvalid
	}
	network, err := o.network.Capture(o.link.cfg.IfName)
	if err != nil {
		return ParentTrialSnapshot{}, err
	}
	o.oldID, o.oldConfig, o.oldNetwork, o.oldAssociation = id, o.link.cfg, network, association
	return ParentTrialSnapshot{Association: association, Network: network}, nil
}

func (o *OwnedLinkParentTrial) RequireOldBSSID(bssid [6]byte) {
	o.mu.Lock()
	o.expectedOldBSSID = bssid
	o.mu.Unlock()
}

// CurrentParentAssociation obtains one completed, owned-profile STATUS
// readback for readiness. It changes no supplicant state.
func (l *Link) CurrentParentAssociation() (ParentAssociation, error) {
	if l == nil {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	return l.associationForProfile(l.netID)
}

// ObserveForSample binds a measurement to the profile owned by the trial
// in its current phase. The selected manager Link still names the original
// profile until Commit, after both candidate transfers are verified.
func (o *OwnedLinkParentTrial) ObserveForSample(ctx context.Context) (ParentAssociation, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return ParentAssociation{}, err
	}
	id := o.oldID
	if o.targetID != "" {
		id = o.targetID
	}
	a, err := o.link.associationForProfile(id)
	if err != nil {
		return ParentAssociation{}, err
	}
	return a, ctx.Err()
}

// ObserveCurrentParentForService refuses to wait behind a mutating supplicant
// operation and checks that the named netdev is still the owned ifindex.
func (l *Link) ObserveCurrentParentForService(ctx context.Context) (ParentAssociation, error) {
	if l == nil || !l.mu.TryLock() {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	defer l.mu.Unlock()
	iface, err := net.InterfaceByName(l.cfg.IfName)
	if err != nil || iface.Index != l.ifindex {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	request := func(cmd string, timeout time.Duration) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if deadline, ok := ctx.Deadline(); ok {
			timeout = min(timeout, time.Until(deadline))
			if timeout <= 0 {
				return "", context.DeadlineExceeded
			}
		}
		return l.requestLocked(cmd, timeout)
	}
	return l.readParentAssociation(l.netID, request)
}

func (l *Link) associationForProfile(profileID string) (ParentAssociation, error) {
	return l.readParentAssociation(profileID, l.request)
}

func (l *Link) readParentAssociation(profileID string, request func(string, time.Duration) (string, error)) (ParentAssociation, error) {
	if profileID == "" || l.cfg.SSID == "" || l.cfg.SAEPassword == "" {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	status, err := request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil || !statusComplete(status) || statusField(status, "id") != profileID {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	bssid, ok := parseMAC(statusField(status, "bssid"))
	freq, ferr := strconv.ParseUint(statusField(status, "freq"), 10, 16)
	a := ParentAssociation{BSSID: bssid, SSID: statusField(status, "ssid"), FrequencyMHz: uint16(freq)}
	if !ok || ferr != nil || !validTrialAssociation(a) || a.SSID != l.cfg.SSID {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	// The trial backend can reproduce only an SAE, PMF-required profile. A
	// completed association alone is insufficient if another actor has edited
	// the selected supplicant network since ownership was established.
	profile, err := readParentProfile(request, l.ifpfx, profileID)
	if err != nil || !profile.matchesAssociation(a) {
		return ParentAssociation{}, ErrParentTrialInvalid
	}
	return a, nil
}

// RequireDetachedRollback makes Join fail closed unless a separate local
// process has armed before SELECT_NETWORK. Only the explicit runtime opt-in
// calls this; test-only pure backends can exercise the state machine without
// launching a process.
func (o *OwnedLinkParentTrial) RequireDetachedRollback(deadline time.Duration) {
	o.mu.Lock()
	o.guardDeadline = deadline
	o.mu.Unlock()
}

func (o *OwnedLinkParentTrial) DisarmDetachedRollback() {
	o.mu.Lock()
	guard := o.detachedGuard
	o.detachedGuard = nil
	o.mu.Unlock()
	if guard != nil {
		guard.Disarm()
	}
}

func (o *OwnedLinkParentTrial) DetachedRollbackArmed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.detachedGuard != nil
}

func (o *OwnedLinkParentTrial) Join(ctx context.Context, target ParentAssociation) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !validTrialAssociation(target) || o.oldID == "" || o.targetID != "" ||
		target.SSID != o.oldConfig.SSID {
		return ErrParentTrialInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	reply, err := o.link.request(o.link.ifpfx+"ADD_NETWORK", 2*time.Second)
	if err != nil {
		return err
	}
	id := netIDFromReply(reply)
	if id == "" || id == o.oldID {
		return ErrParentTrialInvalid
	}
	o.targetAssociation = target
	o.targetID = id // rollback removes even a partially configured profile
	cfg := o.oldConfig
	cfg.BSSID = formatCandidateMAC(target.BSSID)
	cfg.ScanFreqMHz = int(target.FrequencyMHz)
	commands := netCommands(cfg, id)
	for _, command := range commands[:len(commands)-1] { // SELECT_NETWORK starts the trial
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := o.link.requestOK(o.link.ifpfx+command, 2*time.Second); err != nil {
			return err
		}
	}
	if o.guardDeadline > 0 {
		boot, err := routerBootID()
		if err != nil {
			return err
		}
		oldFP, err := readParentProfile(o.link.request, o.link.ifpfx, o.oldID)
		if err != nil {
			return err
		}
		newFP, err := readParentProfile(o.link.request, o.link.ifpfx, o.targetID)
		if err != nil {
			return err
		}
		now, err := parentGuardUptime()
		if err != nil {
			return err
		}
		spec := ParentRollbackSpec{BootID: boot, IfName: o.link.cfg.IfName,
			IfIndex: o.link.ifindex, GlobalCtrl: o.oldConfig.withDefaults().GlobalCtrl,
			OldID: o.oldID, TargetID: o.targetID, Old: o.oldAssociation,
			Target: target, OldProfile: oldFP, NewProfile: newFP,
			DeadlineUptime: now + o.guardDeadline}
		guard, err := StartDetachedParentGuard(spec)
		if err != nil {
			return err
		}
		o.detachedGuard = guard
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := o.link.requestOK(o.link.ifpfx+"SELECT_NETWORK "+id, 2*time.Second); err != nil {
		return err
	}
	return o.waitExact(ctx, target, id)
}

func (o *OwnedLinkParentTrial) Observe() (ParentAssociation, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	a, _, err := o.observe()
	return a, err
}

func (o *OwnedLinkParentTrial) VerifyNetwork(s ParentNetworkState) error { return o.network.Verify(s) }

func (o *OwnedLinkParentTrial) VerifyForwarding(ctx context.Context, a ParentAssociation) error {
	return o.forward.Verify(ctx, o.link.cfg.IfName, a)
}

// Commit swaps the manager's selected Link only after the target association,
// unchanged network ownership and forwarding have been independently proven.
// The old supplicant profile remains available until RunParentTrial has won
// the deadline race; Restore can undo a concurrent or failed promotion.
func (o *OwnedLinkParentTrial) Commit(ctx context.Context, target ParentAssociation) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.targetID == "" || o.oldID == "" || !validTrialAssociation(target) || o.promoted {
		return ErrParentTrialInvalid
	}
	observed, id, err := o.observe()
	if err != nil || id != o.targetID || !sameTrialAssociation(observed, target) {
		return ErrParentTrialInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Recheck forwarding ownership after the probe and immediately before
	// publishing the new manager link; another actor may have changed routes.
	if err := o.network.Verify(o.oldNetwork); err != nil {
		return err
	}
	newConn, err := hostapd.Open(o.oldConfig.withDefaults().GlobalCtrl)
	if err != nil {
		return err
	}
	cfg := o.oldConfig
	cfg.BSSID = formatCandidateMAC(target.BSSID)
	cfg.ScanFreqMHz = int(target.FrequencyMHz)
	newLink := &Link{cfg: cfg, ifindex: o.link.ifindex, netID: o.targetID,
		ifpfx: o.link.ifpfx, g: newConn}
	if err := ctx.Err(); err != nil {
		newConn.Close()
		return err
	}
	if err := o.promote(o.link, newLink); err != nil {
		newConn.Close()
		return err
	}
	o.newLink, o.promoted = newLink, true
	return nil
}

func (o *OwnedLinkParentTrial) Restore(ctx context.Context, snap ParentTrialSnapshot) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.oldID == "" || !validTrialAssociation(snap.Association) {
		return ErrParentTrialInvalid
	}
	var first error
	if o.promoted {
		if err := o.promote(o.newLink, o.link); err != nil {
			first = err
		} else {
			o.promoted = false
		}
	}
	oldConfirmed := false
	if err := o.link.requestOK(o.link.ifpfx+"SELECT_NETWORK "+o.oldID, 2*time.Second); err != nil {
		if first == nil {
			first = err
		}
	} else if err := awaitParentReturn(ctx, o.link.request, o.link.ifpfx, o.oldID, snap.Association, o.targetID, o.targetAssociation); err != nil {
		if first == nil {
			first = err
		}
	} else {
		oldConfirmed = true
	}
	if o.targetID != "" && oldConfirmed {
		if err := o.link.requestOK(o.link.ifpfx+"REMOVE_NETWORK "+o.targetID, 2*time.Second); err != nil && first == nil {
			first = err
		}
		o.targetID = ""
	}
	if o.newLink != nil && !o.promoted {
		o.newLink.Detach()
		o.newLink = nil
	}
	if err := o.network.Restore(snap.Network); err != nil && first == nil {
		first = err
	}
	if err := o.network.Verify(snap.Network); err != nil && first == nil {
		first = err
	}
	return first
}

func (o *OwnedLinkParentTrial) observe() (ParentAssociation, string, error) {
	status, err := o.link.request(o.link.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return ParentAssociation{}, "", err
	}
	if !statusComplete(status) {
		return ParentAssociation{}, "", errors.New("backhaul: no completed parent association")
	}
	bssid, ok := parseMAC(statusField(status, "bssid"))
	freq, ferr := strconv.ParseUint(statusField(status, "freq"), 10, 16)
	a := ParentAssociation{BSSID: bssid, SSID: statusField(status, "ssid"), FrequencyMHz: uint16(freq)}
	if !ok || ferr != nil || !validTrialAssociation(a) {
		return ParentAssociation{}, "", ErrParentTrialInvalid
	}
	return a, statusField(status, "id"), nil
}

func (o *OwnedLinkParentTrial) waitExact(ctx context.Context, want ParentAssociation, id string) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if observed, observedID, err := o.observe(); err == nil && observedID == id && sameTrialAssociation(observed, want) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// FinishApplied releases the old control connection after RunParentTrial has
// returned Applied. The disabled old network is intentionally retained until
// a later guarded cleanup; it is the only recovery profile if a caller fails
// before persisting the selected parent.
func (o *OwnedLinkParentTrial) FinishApplied() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.promoted {
		o.link.Detach()
	}
}
