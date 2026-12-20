package backhaul

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrParentTrialInvalid  = errors.New("backhaul: invalid parent trial")
	ErrParentTrialTimedOut = errors.New("backhaul: parent trial timed out")
)

// ParentAssociation names the actual WPA-completed association. It never
// substitutes a scan result, configured default BSSID, or PHY-rate estimate.
type ParentAssociation struct {
	BSSID        [6]byte
	SSID         string
	FrequencyMHz uint16
}

// ParentNetworkState is the forwarding ownership captured before a trial.
// The trial changes only the supplicant network; its address, route and bridge
// ownership must still match this snapshot before commit and after rollback.
type ParentNetworkState struct {
	Interface       string
	BridgeMaster    string
	Addresses       []string
	MasterAddresses []string
	DefaultRoutes   []string
}

type ParentTrialSnapshot struct {
	Association ParentAssociation
	Network     ParentNetworkState
}

type ParentTrialTarget struct {
	Association ParentAssociation
	Deadline    time.Duration
	// Improvement is optional for legacy recovery trials. Adaptive optimization
	// must supply it; a missing or inconclusive measurement fails closed.
	Improvement ParentTrialImprovement
}

// ParentTrialImprovement measures the same end-to-end service before and after
// association. The implementation owns sampling and its minimum useful gain;
// association, scan RSSI and PHY rates alone cannot satisfy this gate.
type ParentTrialImprovement interface {
	Baseline(context.Context, ParentAssociation) error
	Improved(context.Context, ParentAssociation) error
}

// ParentTrialOps isolates the device operations. Join must stop promptly when
// its context is canceled; Restore must be safe to call after any partial Join.
// VerifyForwarding probes end-to-end using the existing source-bound backhaul
// address. None of these methods may infer success from association alone.
type ParentTrialOps interface {
	Snapshot() (ParentTrialSnapshot, error)
	Join(context.Context, ParentAssociation) error
	Observe() (ParentAssociation, error)
	VerifyNetwork(ParentNetworkState) error
	VerifyForwarding(context.Context, ParentAssociation) error
	Commit(context.Context, ParentAssociation) error
	Restore(context.Context, ParentTrialSnapshot) error
}

type ParentTrialResult struct {
	Applied       bool
	Restored      bool
	ObservedBSSID [6]byte
	Cause         error
	RollbackError error
}

func validTrialAssociation(a ParentAssociation) bool {
	return a.BSSID != ([6]byte{}) && a.BSSID[0]&1 == 0 &&
		a.SSID != "" && len(a.SSID) <= 32 &&
		a.FrequencyMHz >= 2400 && a.FrequencyMHz <= 7125
}

func sameTrialAssociation(a, b ParentAssociation) bool {
	return a.BSSID == b.BSSID && a.SSID == b.SSID && a.FrequencyMHz == b.FrequencyMHz
}

// RunParentTrial starts a local timer before any association mutation. Its
// timeout invokes rollback even while Join or forwarding verification blocks;
// it does not wait for controller contact or a later Ack. Commit and rollback
// race under one lock, so a late successful Join cannot override a timeout.
func RunParentTrial(ops ParentTrialOps, target ParentTrialTarget) ParentTrialResult {
	if ops == nil || !validTrialAssociation(target.Association) ||
		target.Deadline <= 0 || target.Deadline > 120*time.Second {
		return ParentTrialResult{Cause: ErrParentTrialInvalid}
	}
	snap, err := ops.Snapshot()
	if err != nil {
		return ParentTrialResult{Cause: err}
	}
	if !validTrialAssociation(snap.Association) ||
		snap.Association.SSID != target.Association.SSID ||
		sameTrialAssociation(snap.Association, target.Association) ||
		snap.Network.Interface == "" {
		return ParentTrialResult{Cause: ErrParentTrialInvalid}
	}
	if target.Improvement != nil {
		baselineCtx, stop := context.WithTimeout(context.Background(), 4*time.Second)
		err = target.Improvement.Baseline(baselineCtx, snap.Association)
		stop()
		if err != nil {
			return ParentTrialResult{Cause: err}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	state := uint8(0) // 0=running, 1=committed, 2=rolling back
	rollbackDone := make(chan struct{})
	var rollbackErr error
	rollback := func() {
		mu.Lock()
		if state == 1 {
			mu.Unlock()
			return
		}
		if state == 2 {
			mu.Unlock()
			<-rollbackDone
			return
		}
		state = 2
		mu.Unlock()
		cancel()
		restoreCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		rollbackErr = ops.Restore(restoreCtx, snap)
		stop()
		close(rollbackDone)
	}
	timer := time.AfterFunc(target.Deadline, rollback)
	defer timer.Stop()

	if err = ops.Join(ctx, target.Association); err == nil {
		var observed ParentAssociation
		observed, err = ops.Observe()
		if err == nil && !sameTrialAssociation(observed, target.Association) {
			err = ErrParentTrialInvalid
		}
		if err == nil {
			err = ops.VerifyNetwork(snap.Network)
		}
		if err == nil {
			err = ops.VerifyForwarding(ctx, target.Association)
		}
		if err == nil && target.Improvement != nil {
			err = target.Improvement.Improved(ctx, target.Association)
		}
		if err == nil {
			err = ops.Commit(ctx, target.Association)
		}
	}
	if err == nil {
		mu.Lock()
		if state == 0 {
			state = 1
			timer.Stop()
			mu.Unlock()
			return ParentTrialResult{Applied: true, ObservedBSSID: target.Association.BSSID}
		}
		mu.Unlock()
		err = ErrParentTrialTimedOut
	}
	rollback()
	if rollbackErr != nil {
		return ParentTrialResult{Cause: err, RollbackError: rollbackErr}
	}
	observed, verifyErr := ops.Observe()
	if verifyErr == nil && !sameTrialAssociation(observed, snap.Association) {
		verifyErr = errors.New("backhaul: restored association differs from original parent")
	}
	if verifyErr == nil {
		verifyErr = ops.VerifyNetwork(snap.Network)
	}
	if verifyErr == nil {
		probeCtx, stop := context.WithTimeout(context.Background(), 4*time.Second)
		verifyErr = ops.VerifyForwarding(probeCtx, snap.Association)
		stop()
	}
	if verifyErr != nil {
		return ParentTrialResult{Cause: err, RollbackError: verifyErr}
	}
	return ParentTrialResult{Restored: true, ObservedBSSID: observed.BSSID, Cause: err}
}
