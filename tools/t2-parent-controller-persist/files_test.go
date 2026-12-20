//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishCompareAndNoClobber(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("production regular file check requires uid 0")
	}
	d := t.TempDir()
	src := filepath.Join(d, "src")
	dst := filepath.Join(d, "dst")
	if err := os.WriteFile(src, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := identify(dst)
	if err != nil {
		t.Fatal(err)
	}
	newID, err := identify(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = publish(src, dst, newID, nil); err == nil {
		t.Fatal("clobbered existing file")
	}
	if err = publish(src, dst, newID, &newID); err == nil {
		t.Fatal("replaced unrelated generation")
	}
	if err = publish(src, dst, newID, &old); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, []byte("new")) {
		t.Fatal("wrong file")
	}
	link := filepath.Join(d, "link")
	if err = os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if _, err = identify(link); err == nil {
		t.Fatal("symlink accepted")
	}
}
func TestDecisionReceiptIsSingleAssignment(t *testing.T) {
	p := filepath.Join(t.TempDir(), "decision")
	if err := writeOnce(p, []byte("owner-a"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeOnce(p, []byte("owner-b"), 0600); err == nil {
		t.Fatal("decision overwritten")
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != "owner-a" {
		t.Fatal("unexpected decision")
	}
}
func TestRegistrationComparison(t *testing.T) {
	a := instance{PID: 2, Running: true, Command: []string{legacy, "controller"}, Env: map[string]string{"WMESH_AP_MODE": "root"}}
	b := a
	b.PID = 10
	b.Running = false
	if !sameReg(a, b) {
		t.Fatal("respawn changed registration identity")
	}
	b.Command = []string{legacy, "agent"}
	if sameReg(a, b) {
		t.Fatal("role drift accepted")
	}
}
