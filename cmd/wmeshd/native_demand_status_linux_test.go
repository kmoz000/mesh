//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"wantasticmesh/internal/predict"
)

func TestNativeDemandPublishedStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status")
	const peer = "02:aa:bb:cc:dd:ee"
	writer, err := openNativeStatus(path, peer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = openNativeStatus(path, peer); err == nil {
		t.Fatal("duplicate writer was admitted")
	}
	status := func(boot string, at float64) nativeStatus {
		t.Helper()
		s, err := freshNativeStatus(path, boot, at)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := status("boot", 1001); s.Reason != "no_observation" {
		t.Fatalf("unexpected initial status %+v", s)
	}
	advice := &predict.NativeDemandAdvice{Model: "frozen", Profile: "unvalidated_shadow", Validation: "T2 5745/80", Warning: true, Score: 0.3, Threshold: 0.2}
	row := predictSampleRow{Boot: "boot", Interface: "vap1", Ifindex: 9, Uptime: 1000, NativeDemand: advice}
	if err = writer.Encode(row); err != nil {
		t.Fatal(err)
	}
	s := status("boot", 1001)
	if s.Advisory == nil || *s.Advisory != *advice || s.Peer != peer || s.Expires != 6000 {
		t.Fatalf("unexpected available status %+v", s)
	}
	for _, stale := range []nativeStatus{status("boot", 6000), status("new-boot", 1100), status("boot", 999)} {
		if stale.Advisory != nil || stale.State != "unavailable" || stale.Reason != "expired" {
			t.Fatal("retained stale advice")
		}
	}
	if err = writer.Encode(predict.SampleGap{Boot: "boot", Interface: "vap1", Ifindex: 9, Uptime: 3000, Reason: "peer_rssi_unavailable"}); err != nil {
		t.Fatal(err)
	}
	if s := status("boot", 3001); s.Advisory != nil || s.Reason != "peer_rssi_unavailable" {
		t.Fatal("gap retained score")
	}
	row.Uptime = 3003
	if err = writer.Encode(row); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Abrupt exit closes the kernel lock without removing the last file.
	if err = writer.lock.Close(); err != nil {
		t.Fatal(err)
	}
	if s := status("boot", 3004); s.Advisory != nil || s.Reason != "expired" {
		t.Fatal("stopped publisher still available")
	}
	newOwner, err := openNativeStatus(path, "02:11:22:33:44:55")
	if err != nil {
		t.Fatal(err)
	}
	defer newOwner.close()
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("previous configuration retained")
	}
	if err = os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if s := status("boot", 3004); s.Advisory != nil || s.Reason != "expired" {
		t.Fatal("previous generation accepted after restart")
	}
	if err = os.WriteFile(path, []byte(`{"state":"available"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = freshNativeStatus(path, "boot", 3004); err == nil {
		t.Fatal("incomplete status accepted")
	}
}
