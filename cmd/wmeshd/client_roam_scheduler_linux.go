//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/steering"
)

const (
	clientRoamCadence      = 15 * time.Second
	clientRoamCooldown     = 5 * time.Minute
	clientRoamDwellSeconds = 60
	clientRoamGainDB       = 6
)

var clientAPName = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,14}$`)

// The worker visits one explicitly configured AP and one station per pass.
// The cursor and expiring receipts are private to that single goroutine.
type clientRoamScheduler struct {
	ifaces   []string
	next     int
	cursors  map[string][6]byte
	cooldown map[[6]byte]time.Time
	metrics  *kstackMetrics
	socket   func(string) string
	read     func(string, [6]byte) (string, error)
	evaluate func(string, [6]byte, [6]byte, int, io.Writer) (bool, error)
	out      io.Writer
}

func configuredClientAPs() ([]string, error) {
	if !steeringEnabled() {
		return nil, nil
	}
	var names []string
	seen := map[string]bool{}
	for _, name := range splitInterfaces(os.Getenv("WMESH_STEERING_INTERFACES")) {
		if !clientAPName.MatchString(name) || name == "global" {
			return nil, fmt.Errorf("invalid fronthaul AP interface %q", name)
		}
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
		if len(names) > 16 {
			return nil, fmt.Errorf("steering accepts up to 16 fronthaul interfaces")
		}
	}
	return names, nil
}

// Resolve only this interface under conventional hostapd control directories.
// Multiple distinct sockets with the same name cannot identify a unique AP.
func clientRoamSocket(root, name string) string {
	if !clientAPName.MatchString(name) {
		return ""
	}
	paths, _ := filepath.Glob(filepath.Join(root, "hostapd-*", name))
	paths = append(paths, filepath.Join(root, "hostapd", name))
	var result string
	var identity os.FileInfo
	for _, path := range paths {
		dir, err := os.Lstat(filepath.Dir(path))
		if err != nil || !dir.IsDir() {
			continue
		}
		st, err := os.Lstat(path)
		if err != nil || st.Mode()&os.ModeSocket == 0 {
			continue
		}
		if identity != nil && !os.SameFile(identity, st) {
			return ""
		}
		result, identity = path, st
	}
	return result
}

func readRoamStation(socket string, after [6]byte) (string, error) {
	c, err := hostapd.Open(socket)
	if err != nil {
		return "", err
	}
	defer c.Close()
	cmd := "STA-FIRST"
	if after != ([6]byte{}) {
		cmd = "STA-NEXT " + steering.MACString(after)
	}
	const wait = 300 * time.Millisecond
	reply, err := c.Request(cmd, wait)
	if err == nil && after != ([6]byte{}) && strings.HasPrefix(strings.TrimSpace(reply), "FAIL") {
		return c.Request("STA-FIRST", wait)
	}
	return reply, err
}

func settledRoamClient(sta [6]byte, reply string) bool {
	if !protectedClientForRoam(sta, reply) {
		return false
	}
	var seen bool
	for _, line := range strings.Split(reply, "\n") {
		v, ok := strings.CutPrefix(line, "connected_time=")
		if !ok {
			continue
		}
		seconds, err := strconv.ParseUint(strings.TrimSpace(v), 10, 32)
		if seen || err != nil || seconds < clientRoamDwellSeconds {
			return false
		}
		seen = true
	}
	return seen
}

func (s *clientRoamScheduler) pass(now time.Time) {
	for mac, until := range s.cooldown {
		if !now.Before(until) {
			delete(s.cooldown, mac)
		}
	}
	name := s.ifaces[s.next]
	s.next = (s.next + 1) % len(s.ifaces)
	path := s.socket(name)
	if path == "" {
		delete(s.cursors, name)
		return
	}
	row, err := s.read(path, s.cursors[name])
	if err != nil {
		return
	}
	first, _, _ := strings.Cut(strings.TrimSpace(row), "\n")
	sta := parseMAC(first)
	if sta == ([6]byte{}) || sta[0]&1 != 0 {
		delete(s.cursors, name)
		return
	}
	s.cursors[name] = sta
	if now.Before(s.cooldown[sta]) || !settledRoamClient(sta, row) {
		return
	}
	s.metrics.SteeringEvaluations.Add(1)
	s.cooldown[sta] = now.Add(time.Minute) // Space unsuccessful or held measurements too.
	sent, err := s.evaluate(path, sta, [6]byte{}, clientRoamGainDB, s.out)
	if err != nil {
		s.metrics.SteeringEvaluationErrors.Add(1)
		return
	}
	if sent {
		s.metrics.SteeringSent.Add(1)
		s.cooldown[sta] = now.Add(clientRoamCooldown)
	}
}

func (s *clientRoamScheduler) start(ctx context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-timer.C:
				if ctx.Err() != nil {
					return
				}
				s.pass(now)
				timer.Reset(interval)
			}
		}
	}()
	return done
}

func startClientRoaming(m *kstackMetrics, hub *eventHubState) (func(), error) {
	hub.SteeringRequested = steeringEnabled()
	names, err := configuredClientAPs()
	if err != nil {
		return nil, err
	}
	hub.SteeringInterfaces = names
	if len(names) == 0 {
		return func() {}, nil
	}
	s := &clientRoamScheduler{
		ifaces: names, cursors: make(map[string][6]byte), cooldown: make(map[[6]byte]time.Time),
		metrics: m, socket: func(name string) string { return clientRoamSocket("/var/run", name) },
		read: readRoamStation, evaluate: evaluateClientRoam, out: os.Stderr,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := s.start(ctx, clientRoamCadence)
	return func() { cancel(); <-done }, nil
}

func (kmet *kstackMetrics) observeBTM(ev hostapd.BTMResponseEvent) {
	kmet.BTMResponses.Add(1)
	if ev.StatusCode == 0 {
		kmet.BTMAccepts.Add(1)
	} else {
		kmet.BTMRejects.Add(1)
	}
	fmt.Fprintf(os.Stderr, "steering: observed BTM response sta=%x status=%d iface=%s (association outcome unverified)\n", ev.MAC, ev.StatusCode, ev.Iface)
}
