package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"wantasticmesh/internal/qsdk/tdma"
)

func quotaFixture(t *testing.T) (*quotaState, string, quotaOps, *int) {
	t.Helper()
	b, err := quotaPolicy("1 0 30 64 0 1000")
	if err != nil {
		t.Fatal(err)
	}
	s := &quotaState{Identity: "boot/radio", Live: b, Policy: b, Min: 1, Max: 2048, Expected: 30, Empty: true}
	s.Policy.LimitMbps = 5000
	writes := 0
	return s, filepath.Join(t.TempDir(), "receipt.json"), quotaOps{read: func() (quotaState, error) { return *s, nil }, write: func(c tdma.Config) error { writes++; s.Live = c; return errors.New("driver EIO") }}, &writes
}

func TestQSDKLimitPlanApplyRestore(t *testing.T) {
	s, p, o, n := quotaFixture(t)
	if err := quotaReconcile(o, p, false); err != nil || s.Live.LimitMbps != 2048 {
		t.Fatalf("apply: %v %+v", err, s)
	}
	if err := quotaReconcile(o, p, false); err != nil || *n != 1 {
		t.Fatalf("idempotence %v writes %d", err, *n)
	}
	s.Empty = false
	if err := quotaReconcile(o, p, true); err == nil || *n != 1 {
		t.Fatal("restored with live allocation")
	}
	s.Empty = true
	if err := quotaReconcile(o, p, true); err != nil || s.Live.LimitMbps != 30 || *n != 2 {
		t.Fatalf("restore: %v %+v", err, s)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("receipt left after verified restore")
	}
	s.Policy.LimitMbps = 30
	if err := quotaReconcile(o, p, false); err != nil || *n != 2 {
		t.Fatal("explicit 30 policy must stay at 30")
	}
}

func TestQSDKLimitRefusesUnknownAndForeign(t *testing.T) {
	for _, change := range []func(*quotaState){func(s *quotaState) { s.Empty = false }, func(s *quotaState) { s.Max = 0 }, func(s *quotaState) { s.Expected = 15 }, func(s *quotaState) { s.Policy.GroupPolicy = 1 }, func(s *quotaState) { s.Policy.SlotMS = 32 }} {
		s, p, o, n := quotaFixture(t)
		change(s)
		if err := quotaReconcile(o, p, false); err == nil || *n != 0 {
			t.Fatal("unsafe plan approved")
		}
	}
	s, p, o, n := quotaFixture(t)
	if err := quotaReconcile(o, p, false); err != nil {
		t.Fatal(err)
	}
	s.Live.LimitMbps = 500
	if err := quotaReconcile(o, p, true); err == nil || *n != 1 {
		t.Fatal("overwrote third-party config")
	}
	s.Live.LimitMbps = 2048
	s.Identity = "replacement"
	if err := quotaReconcile(o, p, true); err == nil || *n != 1 {
		t.Fatal("overwrote replacement radio")
	}
}

func TestQSDKLimitReadbackFailureRollsBack(t *testing.T) {
	s, p, o, n := quotaFixture(t)
	read := o.read
	calls := 0
	o.read = func() (quotaState, error) {
		calls++
		if calls == 3 {
			return quotaState{}, errors.New("interrupted read")
		}
		return read()
	}
	if err := quotaReconcile(o, p, false); err == nil || *n != 2 || s.Live.LimitMbps != 30 {
		t.Fatalf("failed verified rollback %v %d %+v", err, *n, s)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("retained resolved receipt")
	}
}

func TestQSDKQuotaBaseline(t *testing.T) {
	n, err := quotaBaseline("wifi0:30 wifi1:150", "wifi1")
	if err != nil || n != 150 {
		t.Fatal(n, err)
	}
	for _, v := range []string{"wifi0:15", "wifi1", "wifi1:0", "wifi1:030", "wifi1:-1", "wifi1:1 wifi1:2", "wifi0:1 wifi1:12000"} {
		if _, err := quotaBaseline(v, "wifi1"); err == nil {
			t.Fatalf("accepted %q", v)
		}
	}
}

func TestQSDKLimitExternalTargetDuringPreflightIsNotRolledBack(t *testing.T) {
	s, p, o, n := quotaFixture(t)
	read := o.read
	calls := 0
	o.read = func() (quotaState, error) {
		calls++
		if calls == 2 {
			s.Live.LimitMbps = 2048
		}
		return read()
	}
	if err := quotaReconcile(o, p, false); err == nil || *n != 0 || s.Live.LimitMbps != 2048 {
		t.Fatalf("acted on external target %v, writes=%d", err, *n)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("claimed externally applied change")
	}
}
