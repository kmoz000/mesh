//go:build linux

package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"wantasticmesh/internal/wmproto"
)

func TestFileClaimStoreCASAndRestartReadback(t *testing.T) {
	dir := t.TempDir()
	s := FileClaimStore{Path: filepath.Join(dir, "claims.json")}
	initial := ClaimSnapshot{Schema: 1, Controller: wmproto.NodeID{9},
		Network: wmproto.NetworkID{1}, Revision: 1}
	if err := s.CompareAndSwap(ClaimSnapshot{}, initial); err != nil {
		t.Fatal(err)
	}
	got, exists, err := s.Load()
	if err != nil || !exists || got.Revision != 1 || got.Controller != initial.Controller {
		t.Fatalf("restart readback=%+v %v %v", got, exists, err)
	}
	next := initial
	next.Revision = 2
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- s.CompareAndSwap(initial, next) }()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("CAS allowed %d simultaneous writers", success)
	}
	got, exists, err = s.Load()
	if err != nil || !exists || got.Revision != 2 {
		t.Fatalf("final revision=%+v %v", got, err)
	}
}

func TestFileClaimStoreRejectsSymlinksAndUntrustedMode(t *testing.T) {
	dir := t.TempDir()
	s := FileClaimStore{Path: filepath.Join(dir, "claims.json")}
	if err := os.Symlink(filepath.Join(dir, "other"), s.Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Load(); err == nil {
		t.Fatal("followed symlink file")
	}
	if err := os.Remove(s.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Load(); err == nil {
		t.Fatal("trusted writable directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (FileClaimStore{Path: filepath.Join(alias, "claims.json")}).Load(); err == nil {
		t.Fatal("trusted symlinked directory")
	}
}

func TestFileClaimStoreRejectsSameRevisionTamper(t *testing.T) {
	dir := t.TempDir()
	s := FileClaimStore{Path: filepath.Join(dir, "claims.json")}
	initial := ClaimSnapshot{Schema: 1, Controller: wmproto.NodeID{9},
		Network: wmproto.NetworkID{1}, Revision: 1}
	if err := s.CompareAndSwap(ClaimSnapshot{}, initial); err != nil {
		t.Fatal(err)
	}
	tampered := initial
	tampered.Controller = wmproto.NodeID{8}
	data, err := json.Marshal(tampered)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	next := initial
	next.Revision = 2
	if err := s.CompareAndSwap(initial, next); err == nil {
		t.Fatal("same-revision changed content overwrote expected snapshot")
	}
	if err := os.Remove(s.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.Path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "target"), s.Path+".lock"); err != nil {
		t.Fatal(err)
	}
	if err := s.CompareAndSwap(ClaimSnapshot{}, initial); err == nil {
		t.Fatal("symlinked lock file accepted")
	}
}

func TestFileClaimStoreRejectsWrongOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires disposable root-owned test")
	}
	dir := t.TempDir()
	s := FileClaimStore{Path: filepath.Join(dir, "claims.json")}
	initial := ClaimSnapshot{Schema: 1, Controller: wmproto.NodeID{9},
		Network: wmproto.NetworkID{1}, Revision: 1}
	if err := s.CompareAndSwap(ClaimSnapshot{}, initial); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(s.Path, 65534, -1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Load(); err == nil {
		t.Fatal("wrong-owner ledger accepted")
	}
}
