package mloap

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeGuard struct {
	armed  bool
	events *[]string
}

func (g *fakeGuard) Verify() error {
	*g.events = append(*g.events, "guard:verify")
	if !g.armed {
		return errors.New("guard lost")
	}
	return nil
}
func (g *fakeGuard) Disarm() error {
	*g.events = append(*g.events, "guard:disarm")
	g.armed = false
	return nil
}

type fakeOps struct {
	events              []string
	guard               *fakeGuard
	active              map[string]bool
	failAdd, failRemove string
	failArm             bool
	staged              bool
	dropOnAdd           string
	ambiguous           string
	failFallback        bool
}

func (f *fakeOps) note(s string)             { f.events = append(f.events, s) }
func (f *fakeOps) VerifyOwned(Profile) error { f.note("owned"); return nil }
func (f *fakeOps) VerifyFallback() error {
	f.note("fallback")
	if f.failFallback {
		return errors.New("fallback forwarding down")
	}
	return nil
}
func (f *fakeOps) StagePrivate(config map[string]string) (map[string]string, error) {
	f.note("stage")
	f.staged = true
	out := map[string]string{}
	for name := range config {
		out[name] = "/private/" + name
	}
	return out, nil
}
func (f *fakeOps) ArmRollback(_ Profile, names []string, deadline time.Time) (Guard, error) {
	f.note("arm:" + strings.Join(names, ","))
	if deadline.IsZero() {
		return nil, errors.New("deadline missing")
	}
	f.guard = &fakeGuard{armed: true, events: &f.events}
	if f.failArm {
		return f.guard, errors.New("arm reported an error after spawn")
	}
	return f.guard, nil
}
func (f *fakeOps) AddBSS(l Link, path string) error {
	f.note("add:" + l.Interface)
	if path != "/private/"+l.Interface {
		return errors.New("unowned config")
	}
	f.active[l.Interface] = true // model a partial hostapd ADD even on failure
	if f.dropOnAdd == l.Interface {
		for name := range f.active {
			if name != l.Interface {
				delete(f.active, name)
			}
		}
	}
	if f.failAdd == l.Interface {
		return errors.New("injected add failure")
	}
	return nil
}
func (f *fakeOps) VerifyBSS(l Link) error {
	f.note("up:" + l.Interface)
	if !f.active[l.Interface] {
		return errors.New("BSS absent")
	}
	return nil
}
func (f *fakeOps) RemoveBSS(l Link) error {
	f.note("remove:" + l.Interface)
	if f.failRemove == l.Interface {
		return errors.New("injected remove failure")
	}
	delete(f.active, l.Interface)
	return nil
}
func (f *fakeOps) VerifyStopped(l Link) error {
	f.note("down:" + l.Interface)
	if f.ambiguous == l.Interface {
		return errors.New("socket present despite failed status")
	}
	if f.active[l.Interface] {
		return errors.New("BSS still up")
	}
	return nil
}

func TestTrialReconcileRepairsMissingBSSOnlyWithSurvivor(t *testing.T) {
	f := &fakeOps{active: map[string]bool{}}
	trial, err := Start(testProfile(), strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
	if err != nil {
		t.Fatal(err)
	}
	delete(f.active, "wmml3")
	f.events = nil
	repaired, err := trial.Reconcile()
	if err != nil || !repaired || !f.active["wmml1"] || !f.active["wmml3"] {
		t.Fatalf("reconcile: repaired=%t err=%v active=%v", repaired, err, f.active)
	}
	if strings.Index(strings.Join(f.events, "|"), "up:wmml1") > strings.Index(strings.Join(f.events, "|"), "add:wmml3") {
		t.Fatalf("repaired before verifying survivor: %v", f.events)
	}
	if !f.guard.armed || !f.staged {
		t.Fatal("repair disarmed rollback")
	}
	if err := trial.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestTrialReconcileNeverAddsAmbiguousGuardlessOrFallbacklessBSS(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		ambiguous, guardless, fallbackless bool
	}{
		{"ambiguous socket", true, false, false}, {"guard lost", false, true, false}, {"fallback down", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeOps{active: map[string]bool{}}
			trial, err := Start(testProfile(), strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
			if err != nil {
				t.Fatal(err)
			}
			delete(f.active, "wmml3")
			if tc.ambiguous {
				f.ambiguous = "wmml3"
			}
			if tc.guardless {
				f.guard.armed = false
			}
			if tc.fallbackless {
				f.failFallback = true
			}
			f.events = nil
			if repaired, err := trial.Reconcile(); err == nil || repaired {
				t.Fatalf("reconcile=%t err=%v", repaired, err)
			}
			if strings.Contains(strings.Join(f.events, "|"), "add:") {
				t.Fatalf("unsafe ADD: %v", f.events)
			}
		})
	}
}

func TestTrialReconcileRollsBackWhenNoSurvivorOrRepairBreaksPartner(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		bothDown, breakPartner bool
	}{
		{"both AP links down", true, false}, {"repair drops surviving AP link", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeOps{active: map[string]bool{}}
			trial, err := Start(testProfile(), strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
			if err != nil {
				t.Fatal(err)
			}
			delete(f.active, "wmml3")
			if tc.bothDown {
				delete(f.active, "wmml1")
			}
			if tc.breakPartner {
				f.dropOnAdd = "wmml3"
			}
			f.events = nil
			_, err = trial.Reconcile()
			if err == nil || !trial.closed || f.guard.armed || f.staged || len(f.active) != 0 {
				t.Fatalf("rollback err=%v closed=%t guard=%t stage=%t active=%v", err, trial.closed, f.guard.armed, f.staged, f.active)
			}
			if tc.bothDown && strings.Contains(strings.Join(f.events, "|"), "add:") {
				t.Fatalf("ADD with no survivor: %v", f.events)
			}
		})
	}
}
func (f *fakeOps) CleanStage(_ map[string]string) error {
	f.note("clean")
	f.staged = false
	return nil
}

func TestTrialArmsBeforeAddAndStopsReverseOrder(t *testing.T) {
	f := &fakeOps{active: map[string]bool{}}
	p := testProfile()
	trial, err := Start(p, strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
	if err != nil || trial == nil || !f.guard.armed {
		t.Fatalf("start: %v", err)
	}
	if !reflect.DeepEqual(f.active, map[string]bool{"wmml1": true, "wmml3": true}) {
		t.Fatalf("active %+v", f.active)
	}
	if err := trial.Stop(); err != nil {
		t.Fatal(err)
	}
	if f.guard.armed || f.staged || len(f.active) != 0 {
		t.Fatalf("unsafe stopped state: guard=%v staged=%v active=%v", f.guard.armed, f.staged, f.active)
	}
	events := strings.Join(f.events, "|")
	if strings.Index(events, "arm:wmml1,wmml3") > strings.Index(events, "add:wmml1") ||
		strings.Index(events, "remove:wmml3") > strings.Index(events, "remove:wmml1") ||
		strings.Index(events, "remove:wmml1") > strings.Index(events, "guard:disarm") {
		t.Fatalf("unsafe event order: %s", events)
	}
}

func TestTrialFailedSecondAddRollsBackPartialBSS(t *testing.T) {
	f := &fakeOps{active: map[string]bool{}, failAdd: "wmml3"}
	trial, err := Start(testProfile(), strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
	if err == nil || trial != nil {
		t.Fatalf("failed add returned trial=%v err=%v", trial, err)
	}
	if f.guard.armed || f.staged || len(f.active) != 0 {
		t.Fatalf("partial BSS not removed: guard=%v staged=%v active=%v", f.guard.armed, f.staged, f.active)
	}
}

func TestTrialFailedCleanupKeepsIndependentGuardArmed(t *testing.T) {
	f := &fakeOps{active: map[string]bool{}, failAdd: "wmml3", failRemove: "wmml3"}
	trial, err := Start(testProfile(), strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
	if err == nil || trial == nil || !f.guard.armed || !f.staged {
		t.Fatalf("lost recovery handle or guard: trial=%v err=%v", trial, err)
	}
	f.failRemove = ""
	if err := trial.Stop(); err != nil {
		t.Fatal(err)
	}
	if f.guard.armed || f.staged || len(f.active) != 0 {
		t.Fatal("retry did not clean up")
	}
}

func TestTrialArmErrorWithGuardCleansItBeforeReturning(t *testing.T) {
	f := &fakeOps{active: map[string]bool{}, failArm: true}
	trial, err := Start(testProfile(), strings.Repeat("a", 64), time.Unix(1000, 0), 45*time.Second, f)
	if err == nil || trial != nil || f.guard.armed || f.staged || len(f.active) != 0 {
		t.Fatalf("partial arm left state: trial=%v err=%v guard=%v staged=%v", trial, err, f.guard.armed, f.staged)
	}
}

func TestSupervisedMLOTrialHandlesFaultAndStops(t *testing.T) {
	for _, allLost := range []bool{false, true} {
		ops := &fakeOps{active: map[string]bool{}}
		p := testProfile()
		trial, err := Start(p, strings.Repeat("f", 64), time.Now(), time.Minute, ops)
		if err != nil {
			t.Fatal(err)
		}
		delete(ops.active, p.Links[0].Interface)
		if allLost {
			delete(ops.active, p.Links[1].Interface)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		repairs := 0
		err = trial.Supervise(ctx, time.Millisecond, func() error { repairs++; cancel(); return nil })
		cancel()
		if allLost && (err == nil || repairs != 0) {
			t.Fatalf("lost both: err=%v repairs=%d", err, repairs)
		}
		if !allLost && (err != nil || repairs != 1) {
			t.Fatalf("survivor: err=%v repairs=%d", err, repairs)
		}
		if !trial.closed || len(ops.active) != 0 || ops.guard.armed {
			t.Fatal("trial or guard still active")
		}
	}
}
