//go:build linux

package backhaul

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxParentForwardVerifierUsesRetainedSourceAndFailsClosed(t *testing.T) {
	v, err := NewLinuxParentForwardVerifier("192.0.2.10", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "args")
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+log+"'\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	v.pingBinary = probe
	route := filepath.Join(t.TempDir(), "ip")
	if err := os.WriteFile(route, []byte("#!/bin/sh\necho '192.0.2.1 via 192.0.2.254 dev mesh0 src 192.0.2.10'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	v.routeBinary = route
	if err := v.Verify(context.Background(), "mesh0", oldParent); err != nil {
		t.Fatal(err)
	}
	v.BridgeMaster = "br-lan"
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil ||
		!strings.Contains(err.Error(), "lacks per-port proof") {
		t.Fatalf("bridged path accepted without wireless-port proof: %v", err)
	}
	v.BridgeMaster = ""
	args, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(args); got != "-I\n192.0.2.10\n-c\n2\n-W\n1\n192.0.2.1\n" {
		t.Fatalf("probe args: %q", got)
	}
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil || !strings.Contains(err.Error(), "source-bound forwarding probe") {
		t.Fatalf("failed forwarding accepted: %v", err)
	}
	if err := os.WriteFile(route, []byte("#!/bin/sh\necho '192.0.2.1 via 192.0.2.254 dev eth0 src 192.0.2.10'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(context.Background(), "mesh0", oldParent); err == nil || !strings.Contains(err.Error(), "root route does not use parent") {
		t.Fatalf("wired route accepted: %v", err)
	}
	if _, err := NewLinuxParentForwardVerifier("0.0.0.0", "192.0.2.1"); err == nil {
		t.Fatal("unspecified source accepted")
	}
}
