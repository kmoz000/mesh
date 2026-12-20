//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"wantasticmesh/internal/steering"
)

func TestRoamSchedulerOptInAndFronthaulScope(t *testing.T) {
	t.Setenv("WMESH_STEERING", "0")
	t.Setenv("WMESH_STEERING_INTERFACES", "ap0")
	if names, err := configuredClientAPs(); err != nil || len(names) != 0 {
		t.Fatalf("disabled configuration: %v %v", names, err)
	}
	t.Setenv("WMESH_STEERING", "1")
	t.Setenv("WMESH_STEERING_INTERFACES", "")
	if names, err := configuredClientAPs(); err != nil || len(names) != 0 {
		t.Fatalf("empty scope: %v %v", names, err)
	}
	t.Setenv("WMESH_STEERING_INTERFACES", "ap0,front-2 ap0")
	if names, err := configuredClientAPs(); err != nil || len(names) != 2 {
		t.Fatalf("scope: %v %v", names, err)
	}
	t.Setenv("WMESH_STEERING_INTERFACES", "../bad")
	if _, err := configuredClientAPs(); err == nil {
		t.Fatal("accepted invalid interface")
	}
}

func TestRoamSchedulerRequiresProtectedSettledClient(t *testing.T) {
	sta := [6]byte{2, 3, 4, 5, 6, 7}
	row := "02:03:04:05:06:07\nflags=[AUTH][ASSOC][AUTHORIZED][MFP]"
	for _, r := range []string{row, row + "\nconnected_time=59", row + "[WDS]\nconnected_time=99", row + "\nconnected_time=99\nconnected_time=99"} {
		if settledRoamClient(sta, r) {
			t.Errorf("accepted %s", r)
		}
	}
	if !settledRoamClient(sta, row+"\nconnected_time=60") {
		t.Fatal("eligible client excluded")
	}
}

func TestRoamSchedulerUniqueNamedSocket(t *testing.T) {
	root := t.TempDir()
	listen := func(dir string) {
		d := filepath.Join(root, dir)
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
		c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: filepath.Join(d, "ap0"), Net: "unixgram"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
	}
	listen("hostapd")
	if got := clientRoamSocket(root, "ap0"); got != filepath.Join(root, "hostapd", "ap0") {
		t.Fatalf("canonical: %q", got)
	}
	if got := clientRoamSocket(root, "ap1"); got != "" {
		t.Fatalf("out-of-scope socket: %q", got)
	}
	listen("hostapd-phy0")
	if got := clientRoamSocket(root, "ap0"); got != "" {
		t.Fatalf("ambiguous: %q", got)
	}
}

func TestRoamSchedulerRotationCooldownAndCounters(t *testing.T) {
	mac := [6]byte{2, 0, 0, 0, 0, 1}
	m := &kstackMetrics{}
	s := &clientRoamScheduler{ifaces: []string{"ap0", "ap1"}, cursors: map[string][6]byte{}, cooldown: map[[6]byte]time.Time{}, metrics: m, socket: func(n string) string { return n }, out: io.Discard}
	var paths []string
	s.read = func(path string, after [6]byte) (string, error) {
		paths = append(paths, path)
		if len(paths) > 2 && after != mac {
			t.Fatal("station cursor lost")
		}
		return steering.MACString(mac) + "\nflags=[AUTH][ASSOC][AUTHORIZED][MFP]\nconnected_time=100", nil
	}
	s.evaluate = func(path string, sta, target [6]byte, gain int, _ io.Writer) (bool, error) {
		if target != ([6]byte{}) || sta != mac || gain != 6 {
			t.Fatal("expected measured automatic selection")
		}
		return path == "ap0", nil
	}
	now := time.Now()
	s.pass(now)
	s.pass(now.Add(time.Second))
	s.pass(now.Add(2 * time.Second))
	s.pass(now.Add(clientRoamCooldown))
	if fmt.Sprint(paths) != "[ap0 ap1 ap0 ap1]" || m.SteeringEvaluations.Load() != 2 || m.SteeringSent.Load() != 1 || m.SteeringEvaluationErrors.Load() != 0 {
		t.Fatal(paths, m.SteeringEvaluations.Load(), m.SteeringSent.Load())
	}
}

func TestRoamSchedulerStopDrainsOneWorker(t *testing.T) {
	row := "02:03:04:05:06:07\nflags=[AUTH][ASSOC][AUTHORIZED][MFP]\nconnected_time=300"
	s := &clientRoamScheduler{ifaces: []string{"ap0"}, cursors: map[string][6]byte{}, cooldown: map[[6]byte]time.Time{}, metrics: &kstackMetrics{}, socket: func(n string) string { return n }, read: func(string, [6]byte) (string, error) { return row, nil }}
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s.evaluate = func(string, [6]byte, [6]byte, int, io.Writer) (bool, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return false, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	done := s.start(ctx, time.Millisecond)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker didn't start")
	}
	stop()
	select {
	case <-done:
		t.Fatal("shutdown returned during evaluation")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not drain")
	}
	if calls.Load() != 1 {
		t.Fatalf("%d overlapping evaluations", calls.Load())
	}
}
