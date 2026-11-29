//go:build linux

package backhaul

import (
	"context"
	"errors"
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
	link      *Link
	network   ParentNetworkGuard
	forward   ParentForwardVerifier
	mu        sync.Mutex
	oldID     string
	targetID  string
	oldConfig Config
}

func NewOwnedLinkParentTrial(l *Link, network ParentNetworkGuard, forward ParentForwardVerifier) (*OwnedLinkParentTrial, error) {
	if l == nil || l.netID == "" || l.g == nil || l.cfg.SSID == "" || l.cfg.SAEPassword == "" ||
		network == nil || forward == nil {
		return nil, ErrParentTrialInvalid
	}
	return &OwnedLinkParentTrial{link: l, network: network, forward: forward}, nil
}

func (o *OwnedLinkParentTrial) Snapshot() (ParentTrialSnapshot, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.targetID != "" || o.link == nil || o.link.netID == "" {
		return ParentTrialSnapshot{}, ErrParentTrialInvalid
	}
	association, id, err := o.observe()
	if err != nil || id != o.link.netID || association.SSID != o.link.cfg.SSID {
		return ParentTrialSnapshot{}, ErrParentTrialInvalid
	}
	network, err := o.network.Capture(o.link.cfg.IfName)
	if err != nil {
		return ParentTrialSnapshot{}, err
	}
	o.oldID, o.oldConfig = id, o.link.cfg
	return ParentTrialSnapshot{Association: association, Network: network}, nil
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

func (o *OwnedLinkParentTrial) Restore(ctx context.Context, snap ParentTrialSnapshot) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.oldID == "" || !validTrialAssociation(snap.Association) {
		return ErrParentTrialInvalid
	}
	var first error
	if err := o.link.requestOK(o.link.ifpfx+"SELECT_NETWORK "+o.oldID, 2*time.Second); err != nil {
		first = err
	} else if err := o.waitExact(ctx, snap.Association, o.oldID); err != nil {
		first = err
	}
	if o.targetID != "" {
		if err := o.link.requestOK(o.link.ifpfx+"REMOVE_NETWORK "+o.targetID, 2*time.Second); err != nil && first == nil {
			first = err
		}
		o.targetID = ""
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

// Promote must be called only after RunParentTrial returned Applied, under the
// manager's exclusive work gate. It returns a new Link rather than mutating a
// config that concurrent telemetry may be reading. The caller must atomically
// replace its managed pointer/config, then Detach the old Link.
func (o *OwnedLinkParentTrial) Promote(target ParentAssociation) (*Link, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.targetID == "" || o.oldID == "" || !validTrialAssociation(target) {
		return nil, ErrParentTrialInvalid
	}
	observed, id, err := o.observe()
	if err != nil || id != o.targetID || !sameTrialAssociation(observed, target) {
		return nil, ErrParentTrialInvalid
	}
	newConn, err := hostapd.Open(o.oldConfig.withDefaults().GlobalCtrl)
	if err != nil {
		return nil, err
	}
	if err := o.link.requestOK(o.link.ifpfx+"REMOVE_NETWORK "+o.oldID, 2*time.Second); err != nil {
		newConn.Close()
		return nil, err
	}
	cfg := o.oldConfig
	cfg.BSSID = formatCandidateMAC(target.BSSID)
	cfg.ScanFreqMHz = int(target.FrequencyMHz)
	newLink := &Link{cfg: cfg, ifindex: o.link.ifindex, netID: o.targetID,
		ifpfx: o.link.ifpfx, g: newConn}
	o.oldID, o.targetID = "", ""
	return newLink, nil
}
