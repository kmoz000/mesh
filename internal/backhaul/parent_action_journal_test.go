package backhaul

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestJournalRecordsActualParentCallsAndRollback(t *testing.T) {
	for _, failForward := range []bool{false, true} {
		f := newFakeParentTrial()
		if failForward {
			f.forwardErr = errors.New("target unavailable")
		}
		j := NewParentActionJournal("boot-1", func() (time.Duration, error) { return time.Second, nil })
		ops := j.ObserveOps(f, 99, 3, "mesh0")
		r := RunParentTrial(ops, ParentTrialTarget{Association: newParent, Deadline: time.Second})
		got := j.Snapshot()
		want := "commit"
		if failForward {
			want = "restore"
		}
		if (failForward && !r.Restored) || (!failForward && !r.Applied) ||
			got.Complete || got.ExternalOwners != "unobserved" || !got.ClockValid ||
			len(got.Events) != 4 || got.Events[0].Action != "join" || got.Events[2].Action != want ||
			got.StartMS != 1000 || got.EndMS != 1000 || got.InFlight != 0 || got.BootID != "boot-1" {
			t.Fatalf("result=%+v receipt=%+v", r, got)
		}
		for i, e := range got.Events {
			wantPhase := "begin"
			if i%2 == 1 {
				wantPhase = "returned"
			}
			if e.Sequence != uint64(i+1) || e.Call != uint64(i/2*2+1) || e.Phase != wantPhase ||
				e.Interface != "mesh0" || e.Radio != 3 || e.Trial != 99 || e.BSSID == "" {
				t.Fatalf("bad receipt %+v", e)
			}
		}
	}
}

func TestJournalRefusesForeignSilenceAndShowsRetentionAndClockGaps(t *testing.T) {
	var now time.Duration
	var clockErr error
	j := NewParentActionJournal("boot-1", func() (time.Duration, error) { return now, clockErr })
	f := newFakeParentTrial()
	// A foreign owner can change the association without calling our ops.
	if err := f.Join(context.Background(), newParent); err != nil {
		t.Fatal(err)
	}
	quiet := j.Snapshot()
	if quiet.Complete || quiet.ExternalOwners != "unobserved" || len(quiet.Events) != 0 {
		t.Fatalf("foreign intervention reported as globally covered: %+v", quiet)
	}
	ops := j.ObserveOps(f, 7, 1, "mesh0")
	for i := 0; i < parentActionLimit; i++ {
		now += time.Second
		if err := ops.Join(context.Background(), newParent); err != nil {
			t.Fatal(err)
		}
	}
	full := j.Snapshot()
	if len(full.Events) != parentActionLimit || full.FirstSequence != 65 || full.DroppedThrough != 64 ||
		full.LastSequence != 128 || full.StartMS <= quiet.StartMS {
		t.Fatalf("eviction hidden: %+v", full)
	}
	clockErr = errors.New("uptime unavailable")
	if r := j.Snapshot(); r.ClockValid || r.ClockGaps != 1 || len(r.Events) != 0 || r.DroppedThrough != 128 {
		t.Fatalf("missing clock retained covered history: %+v", r)
	}
	clockErr = nil
	now = 2 * time.Second
	if r := j.Snapshot(); !r.ClockValid || r.StartMS != 2000 || r.ClockGaps != 1 {
		t.Fatalf("new interval: %+v", r)
	}
	now = time.Second
	if r := j.Snapshot(); r.ClockValid || r.ClockGaps != 2 {
		t.Fatalf("clock regression accepted: %+v", r)
	}
	other := NewParentActionJournal("boot-1", func() (time.Duration, error) { return now, nil })
	if other.Epoch() == j.Epoch() {
		t.Fatal("process restart reused journal identity")
	}
}
