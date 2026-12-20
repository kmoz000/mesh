//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAPPairRendezvousWithdrawsOnlyOwnedInode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "interfaces")
	names := []string{"ath4", "ath5"}
	drop, err := publishAPPair(dir, names)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "ath4\nath5\n" {
		t.Fatalf("published %q: %v", data, err)
	}
	if _, err := publishAPPair(dir, names); err == nil {
		t.Fatal("overwrote published rendezvous")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("foreign\n"), 0600); err != nil {
		t.Fatal(err)
	}
	drop()
	if data, err := os.ReadFile(path); err != nil || string(data) != "foreign\n" {
		t.Fatal("removed unrelated replacement")
	}
}

func TestAPPairNeedsExplicitBoundAndDistinctUnicastIdentities(t *testing.T) {
	spec := "cawds25,12,02:00:00:00:00:01,02:00:00:00:00:02"
	if p, err := parseAPHoldPair("", 0, 2); err != nil || p != nil {
		t.Fatal("changed default single allocator")
	}
	if _, err := parseAPHoldPair(spec, 11*time.Second, 2); err != nil {
		t.Fatal(err)
	}
	for _, args := range []struct {
		spec string
		ttl  time.Duration
	}{
		{spec, 0}, {spec, 61 * time.Second}, {"", 10 * time.Second},
		{"cawds25,12,02:00:00:00:00:01,02:00:00:00:00:01", 10 * time.Second},
		{"cawds25,-1,02:00:00:00:00:01,02:00:00:00:00:02", 10 * time.Second},
	} {
		if _, err := parseAPHoldPair(args.spec, args.ttl, 2); err == nil {
			t.Fatalf("accepted invalid pair %v", args)
		}
	}
}
