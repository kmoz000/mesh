package backhaul

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

var (
	oldParent = ParentAssociation{BSSID: [6]byte{2, 1, 2, 3, 4, 5}, SSID: "mesh", FrequencyMHz: 5180}
	newParent = ParentAssociation{BSSID: [6]byte{2, 1, 2, 3, 4, 6}, SSID: "mesh", FrequencyMHz: 5955}
)

type fakeParentTrial struct {
	mu               sync.Mutex
	current          ParentAssociation
	network          ParentNetworkState
	joinBlock        bool
	wrongAssociation bool
	breakNetwork     bool
	forwardErr       error
	commitErr        error
	joins, restores  int
}

func newFakeParentTrial() *fakeParentTrial {
	return &fakeParentTrial{current: oldParent, network: ParentNetworkState{
		Interface: "mesh0", BridgeMaster: "br-lan", Addresses: []string{"10.98.98.2/30"},
		DefaultRoutes: []string{"default via 10.98.98.1 dev mesh0 metric 100"},
	}}
}

func (f *fakeParentTrial) Snapshot() (ParentTrialSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return ParentTrialSnapshot{Association: f.current, Network: f.network}, nil
}

func (f *fakeParentTrial) Join(ctx context.Context, target ParentAssociation) error {
	f.mu.Lock()
	f.joins++
	block := f.joinBlock
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.wrongAssociation {
		f.current = target
	}
	if f.breakNetwork {
		f.network.BridgeMaster = "other-bridge"
	}
	return nil
}

func (f *fakeParentTrial) Observe() (ParentAssociation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current, nil
}

func (f *fakeParentTrial) VerifyNetwork(want ParentNetworkState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.network.BridgeMaster != want.BridgeMaster {
		return errors.New("bridge owner changed")
	}
	return nil
}

func (f *fakeParentTrial) VerifyForwarding(_ context.Context, a ParentAssociation) error {
	if a.BSSID == newParent.BSSID {
		return f.forwardErr
	}
	return nil
}

func (f *fakeParentTrial) Commit(_ context.Context, _ ParentAssociation) error { return f.commitErr }

func (f *fakeParentTrial) Restore(_ context.Context, snap ParentTrialSnapshot) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restores++
	f.current, f.network = snap.Association, snap.Network
	return nil
}

type simulatedImprovement struct {
	baselineErr        error
	improvedErr        error
	baseline, improved int
}

func (m *simulatedImprovement) Baseline(_ context.Context, a ParentAssociation) error {
	m.baseline++
	if a != oldParent {
		return ErrParentTrialInvalid
	}
	return m.baselineErr
}

func (m *simulatedImprovement) Improved(_ context.Context, a ParentAssociation) error {
	m.improved++
	if a != newParent {
		return ErrParentTrialInvalid
	}
	return m.improvedErr
}

func TestAdaptiveTrialRequiresMeasuredImprovementAfterForwarding(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		baselineErr, improvedErr error
		apply, restore           bool
	}{
		{"improved", nil, nil, true, false},
		{"inconclusive baseline", errors.New("no baseline"), nil, false, false},
		{"no measured gain", nil, errors.New("no gain"), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeParentTrial()
			m := &simulatedImprovement{baselineErr: tc.baselineErr, improvedErr: tc.improvedErr}
			got := RunParentTrial(f, ParentTrialTarget{Association: newParent,
				Deadline: time.Second, Improvement: m})
			if got.Applied != tc.apply || got.Restored != tc.restore ||
				m.baseline != 1 || (tc.baselineErr == nil && m.improved != 1) ||
				(tc.baselineErr != nil && (m.improved != 0 || f.joins != 0)) {
				t.Fatalf("result=%+v measurements=%+v joins=%d", got, m, f.joins)
			}
		})
	}
}

func TestParentTrialCommitsOnlyAfterExactAssociationAndForwarding(t *testing.T) {
	f := newFakeParentTrial()
	got := RunParentTrial(f, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if !got.Applied || got.Restored || got.Cause != nil || got.ObservedBSSID != newParent.BSSID {
		t.Fatalf("result=%+v", got)
	}
	time.Sleep(20 * time.Millisecond)
	if f.restores != 0 || f.current != newParent {
		t.Fatalf("committed trial rolled back: %+v", f)
	}
}

func TestParentTrialRollsBackWrongAssociationForwardingAndNetwork(t *testing.T) {
	for name, edit := range map[string]func(*fakeParentTrial){
		"wrong AP":         func(f *fakeParentTrial) { f.wrongAssociation = true },
		"no forwarding":    func(f *fakeParentTrial) { f.forwardErr = errors.New("probe failed") },
		"promotion failed": func(f *fakeParentTrial) { f.commitErr = errors.New("promotion failed") },
		"bridge drift":     func(f *fakeParentTrial) { f.breakNetwork = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeParentTrial()
			edit(f)
			got := RunParentTrial(f, ParentTrialTarget{Association: newParent, Deadline: time.Second})
			if got.Applied || !got.Restored || got.Cause == nil || got.ObservedBSSID != oldParent.BSSID ||
				f.restores != 1 || f.current != oldParent || f.network.BridgeMaster != "br-lan" {
				t.Fatalf("result=%+v fake=%+v", got, f)
			}
		})
	}
}

func TestParentTrialLocalDeadlineCancelsBlockedJoinAndRestores(t *testing.T) {
	f := newFakeParentTrial()
	f.joinBlock = true
	start := time.Now()
	got := RunParentTrial(f, ParentTrialTarget{Association: newParent, Deadline: 25 * time.Millisecond})
	if got.Applied || !got.Restored || f.restores != 1 || time.Since(start) > time.Second {
		t.Fatalf("deadline did not restore promptly: result=%+v fake=%+v", got, f)
	}
}

func TestParentTrialRejectsMissingSnapshotBeforeMutation(t *testing.T) {
	f := newFakeParentTrial()
	f.current.BSSID = [6]byte{}
	got := RunParentTrial(f, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if !errors.Is(got.Cause, ErrParentTrialInvalid) || f.joins != 0 || f.restores != 0 {
		t.Fatalf("invalid snapshot entered trial: %+v fake=%+v", got, f)
	}
}

// The backend can acknowledge SELECT_NETWORK while the old path is still down.
type unconfirmedRestore struct{ *fakeParentTrial }

func (f unconfirmedRestore) Restore(context.Context, ParentTrialSnapshot) error { return nil }

func TestParentTrialReportsUnconfirmedRestore(t *testing.T) {
	f := unconfirmedRestore{newFakeParentTrial()}
	f.forwardErr = errors.New("candidate cannot forward")
	got := RunParentTrial(f, ParentTrialTarget{Association: newParent, Deadline: time.Second})
	if got.Applied || got.Restored || got.RollbackError == nil || !errors.Is(got.Cause, f.forwardErr) {
		t.Fatalf("unconfirmed rollback: %+v", got)
	}
}
