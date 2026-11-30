// Command t2-parent-controller-trial runs a bounded, volatile trial of the
// existing OpenWrt root controller instance. Its watchdog always rolls back.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const live = "/usr/sbin/wmeshd"
const status = "/tmp/wmesh-status.json"
const trialLock = "/tmp/.cameshd-parent-controller-trial.lock"
const admin = "/etc/wmeshd/admin-stations.json"

var addArgs = []string{"-protocol-v3-experimental", "-auto-parent-experimental", "-remote-parent-proof-experimental", "-parent-admin-stations-file", admin}

type instance struct {
	Running    bool
	PID        int `json:"pid"`
	Command    []string
	Env        map[string]string
	Respawn    struct{ Threshold, Timeout, Retry int }
	Definition string
}
type spec struct {
	Base                 string
	Old, New             string
	OldPID, OwnerPID     int
	OwnerStart, OldStart string
	Registration         instance
	Seconds              int
	Relay                *relaySpec
}

func (s spec) private(name string) string { return filepath.Join(s.Base, "private", name) }
func (s spec) old() string                { return filepath.Join(s.Base, "legacy-wmeshd") }
func (s spec) launcher() string           { return filepath.Join(s.Base, "launcher") }
func sha(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func ubus(method, payload string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "ubus", "call", "service", method, payload).CombinedOutput()
}
func readInstance() (instance, error) {
	var svc map[string]struct{ Instances map[string]instance }
	b, e := ubus("list", `{"name":"wmeshd","verbose":true}`)
	if e != nil {
		return instance{}, e
	}
	if e = json.Unmarshal(b, &svc); e != nil {
		return instance{}, e
	}
	inst := svc["wmeshd"].Instances
	i, ok := inst["instance1"]
	if !ok || len(inst) != 1 {
		return instance{}, errors.New("expected only wmeshd/instance1")
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return instance{}, err
	}
	instRaw := doc["wmeshd"]["instances"].(map[string]any)["instance1"].(map[string]any)
	for _, k := range []string{"pid", "running", "exit_code"} {
		delete(instRaw, k)
	}
	definition, err := json.Marshal(doc["wmeshd"])
	if err != nil {
		return instance{}, err
	}
	i.Definition = string(definition)
	return i, nil
}
func registrationEqual(a, b instance) bool {
	a.Running = false
	a.PID = 0
	b.Running = false
	b.PID = 0
	return reflect.DeepEqual(a, b)
}
func statPID(pid int) (pp int, ticks string, e error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return
	}
	end := strings.LastIndexByte(string(b), ')')
	p := strings.Fields(string(b[end+1:]))
	if len(p) < 20 {
		return 0, "", errors.New("malformed proc stat")
	}
	pp, e = strconv.Atoi(p[1])
	return pp, p[19], e
}
func same(a, b string) bool {
	x, e := os.Stat(a)
	if e != nil {
		return false
	}
	y, e := os.Stat(b)
	return e == nil && os.SameFile(x, y)
}
func checkPID(i instance, exe string, argv []string) (string, error) {
	if !i.Running || i.PID <= 1 {
		return "", errors.New("instance has no running PID")
	}
	p := fmt.Sprintf("/proc/%d/", i.PID)
	pp, t, e := statPID(i.PID)
	if e != nil || pp != 1 || !same(p+"exe", exe) {
		return "", errors.New("unverified process identity")
	}
	b, e := os.ReadFile(p + "cmdline")
	if e != nil || !bytes.Equal(b, []byte(strings.Join(argv, "\x00")+"\x00")) {
		return "", errors.New("process argv differs")
	}
	pp, t2, e := statPID(i.PID)
	if e != nil || pp != 1 || t2 != t {
		return "", errors.New("process changed during identity check")
	}
	return t, nil
}
func mounted(path string) (bool, bool, error) {
	b, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return false, false, e
	}
	n := 0
	ro := false
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) > 5 && f[4] == path {
			n++
			ro = strings.Contains(","+f[5]+",", ",ro,")
		}
	}
	if n > 1 {
		return true, false, errors.New("stacked mount")
	}
	return n == 1, ro, nil
}
func bindRO(src, dst string) error {
	if e := syscall.Mount(src, dst, "", syscall.MS_BIND, ""); e != nil {
		return e
	}
	if e := syscall.Mount("", dst, "", syscall.MS_REMOUNT|syscall.MS_BIND|syscall.MS_RDONLY|syscall.MS_NOSUID|syscall.MS_NODEV, ""); e != nil {
		return e
	}
	on, ro, e := mounted(dst)
	if e != nil || !on || !ro || !same(src, dst) {
		return errors.New("read-only bind verification failed")
	}
	return nil
}
func fresh(s spec, since time.Time) bool {
	f, e := os.OpenFile(status, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 || st.Size() > 4<<20 || st.ModTime().Before(since) {
		return false
	}
	var v struct {
		At         time.Time
		Role       string
		NodeID     string `json:"node_id"`
		NetworkID  string `json:"network_id"`
		Controller struct {
			ID    string
			Alive bool
		}
		Backhaul struct {
			Managed, Up bool
			Interface   string
			Path        string `json:"selected_path"`
		}
	}
	if json.NewDecoder(io.LimitReader(f, 4<<20)).Decode(&v) != nil {
		return false
	}
	a := s.Registration.Command
	timely := v.NetworkID == a[3] && !v.At.Before(since.Truncate(time.Second)) && time.Since(v.At) >= -time.Second && time.Since(v.At) < 15*time.Second
	if s.Relay != nil {
		return timely && v.Role == "agent" && v.NodeID == a[13] && v.Controller.ID == a[5] && v.Controller.Alive && v.Backhaul.Managed && v.Backhaul.Up && v.Backhaul.Interface == s.Relay.Station && v.Backhaul.Path == "single"
	}
	return timely && v.Role == "controller" && v.NodeID == a[9]
}
func waitLive(s spec, candidate bool, since time.Time, limit time.Duration) (instance, string, error) {
	exe := live
	argv := s.Registration.Command
	if candidate {
		exe = s.private("cameshd")
		argv = append([]string{exe}, argv[1:]...)
		argv = append(argv, s.extraArgs()...)
	}
	var observedPID int
	var observedStart string
	for until := time.Now().Add(limit); time.Now().Before(until); {
		i, e := readInstance()
		if e == nil && registrationEqual(s.Registration, i) {
			t, e := checkPID(i, exe, argv)
			if e == nil && (observedPID != i.PID || observedStart != t) {
				observedPID, observedStart = i.PID, t
				since = time.Now()
			}
			if e == nil && fresh(s, since) {
				if s.Relay != nil {
					if err := s.verifyRelayState(i.PID); err != nil {
						time.Sleep(200 * time.Millisecond)
						continue
					}
				}
				return i, t, nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return instance{}, "", errors.New("timed out verifying process, original registration and fresh root status")
}

// Hold a kernel process handle before reading procfs and procd again. A
// reused numeric PID can never receive a signal through this handle.
func pinnedProcess(pid int) (*os.Process, error) {
	p, err := os.FindProcess(pid)
	if err != nil {
		return nil, err
	}
	h, ok := any(p).(interface{ WithHandle(func(uintptr)) error })
	if !ok || h.WithHandle(func(uintptr) {}) != nil {
		p.Release()
		return nil, errors.New("Linux pidfd required")
	}
	return p, nil
}
func terminateOwned(s spec, expected instance, exe string, argv []string, start string) error {
	p, err := pinnedProcess(expected.PID)
	if err != nil {
		return err
	}
	defer p.Release()
	liveInst, err := readInstance()
	if err != nil || liveInst.PID != expected.PID || !registrationEqual(liveInst, s.Registration) {
		return errors.New("procd owner changed before signal")
	}
	confirmed, err := checkPID(liveInst, exe, argv)
	if err != nil || confirmed != start {
		return errors.New("process owner changed before pidfd TERM")
	}
	return p.Signal(syscall.SIGTERM)
}
func quote(x string) string { return "'" + strings.ReplaceAll(x, "'", "'\\''") + "'" }
func launcher(s spec) string {
	a := s.Registration.Command[1:]
	var b strings.Builder
	fmt.Fprintf(&b, "#!/bin/sh\nif [ \"$PPID\" = 1 ] && [ \"$#\" = %d ]", len(a))
	for i, x := range a {
		fmt.Fprintf(&b, " && [ \"${%d}\" = %s ]", i+1, quote(x))
	}
	fmt.Fprintf(&b, "; then\n exec %s \"$@\"", quote(s.private("cameshd")))
	for _, x := range s.extraArgs() {
		fmt.Fprintf(&b, " %s", quote(x))
	}
	fmt.Fprintf(&b, "\nfi\nexec %s \"$@\"\n", quote(s.old()))
	return b.String()
}
func write(s spec, name, value string) error {
	return os.WriteFile(s.private(name), []byte(value+"\n"), 0600)
}
func exists(path string) bool { _, e := os.Stat(path); return e == nil }
func event(s spec, msg string) {
	f, e := os.OpenFile(s.private("events"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e == nil {
		fmt.Fprintln(f, time.Now().UTC().Format(time.RFC3339Nano), msg)
		f.Close()
	}
}
func rollback(s spec) error {
	on, _, e := mounted(live)
	if e != nil {
		return e
	}
	if on {
		if !same(live, s.launcher()) {
			return errors.New("refusing to remove foreign mount")
		}
		if e = syscall.Unmount(live, syscall.MNT_DETACH); e != nil {
			return e
		}
		event(s, "launcher_unmounted")
	}
	if on, _, e = mounted(live); e != nil || on {
		return errors.New("stock path still mounted")
	}
	hash, e := sha(live)
	if e != nil || hash != s.Old {
		return errors.New("stock executable digest changed")
	}
	pinned, _, e := mounted(s.old())
	if e != nil {
		return e
	}
	if pinned && !same(s.old(), live) {
		return errors.New("unexpected legacy bind")
	}
	i, e := readInstance()
	if e != nil || !registrationEqual(s.Registration, i) {
		return errors.New("registration changed before rollback")
	}
	since := time.Now().Add(-12 * time.Second)
	if i.Running {
		if _, oldErr := checkPID(i, live, s.Registration.Command); oldErr != nil {
			exe := s.private("cameshd")
			argv := append([]string{exe}, s.Registration.Command[1:]...)
			argv = append(argv, s.extraArgs()...)
			t, e := checkPID(i, exe, argv)
			if e != nil {
				return errors.New("unrecognized process during rollback")
			}
			since = time.Now()
			if e := terminateOwned(s, i, exe, argv, t); e != nil {
				return e
			}
			event(s, "candidate_term_requested")
		}
	} else {
		since = time.Now()
	}
	i, t, e := waitLive(s, false, since, 25*time.Second)
	if e != nil {
		return e
	}
	if pinned {
		if e = syscall.Unmount(s.old(), syscall.MNT_DETACH); e != nil {
			return e
		}
	}
	event(s, fmt.Sprintf("stock_restored pid=%d start=%s status=fresh registration=original", i.PID, t))
	return write(s, "restored", "ok")
}
func watch(s spec) error {
	// fd 3 holds the inherited exclusive trial lock until restoration completes.
	lock := os.NewFile(3, "trial lock")
	defer lock.Close()
	_, ownerStart, e := statPID(s.OwnerPID)
	if e != nil || ownerStart != s.OwnerStart {
		return errors.New("trial owner changed before arming")
	}
	owner, e := pinnedProcess(s.OwnerPID)
	if e != nil {
		return e
	}
	defer owner.Release()
	st, err := lock.Stat()
	location, le := os.Lstat(trialLock)
	if err != nil || le != nil || !os.SameFile(st, location) || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("invalid inherited guard lock")
	}
	_, t, err := statPID(s.OwnerPID)
	if err != nil || t != s.OwnerStart || os.Getppid() != s.OwnerPID || !same(fmt.Sprintf("/proc/%d/exe", s.OwnerPID), "/proc/self/exe") {
		return errors.New("setup owner changed after opening pidfd")
	}
	event(s, "watchdog_armed")
	if e = write(s, "armed", strconv.Itoa(os.Getpid())); e != nil {
		return e
	}
	until := time.Now().Add(time.Duration(s.Seconds) * time.Second)
	for time.Now().Before(until) && !exists(s.private("abort")) {
		_, t, e := statPID(s.OwnerPID)
		if !exists(s.private("active")) && (e != nil || t != s.OwnerStart) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Fence the setup process before rollback if it has not declared the
	// candidate active. It performs no mutations after creating that marker.
	if !exists(s.private("active")) {
		_ = owner.Kill()
	}
	event(s, "rollback_started")
	// A signal/exec or respawn may be in flight. Retry only owned operations.
	var last error
	for i := 0; i < 4; i++ {
		if last = rollback(s); last == nil {
			return nil
		}
		event(s, "rollback_retry "+last.Error())
		time.Sleep(time.Second)
	}
	return last
}
func setup(candidate, oldHash, newHash string, secs int, relay *relaySpec) (s spec, err error) {
	if os.Geteuid() != 0 || secs < 25 || secs > 180 || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(oldHash) || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(newHash) || oldHash == newHash {
		return s, errors.New("need root, separate SHA256 digests and 25..180 seconds")
	}
	if !same("/proc/1/ns/mnt", "/proc/self/ns/mnt") {
		return s, errors.New("not in procd mount namespace")
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/tmp", &fs) != nil || fs.Type != 0x01021994 {
		return s, errors.New("/tmp must be tmpfs")
	}
	st, e := os.Lstat(live)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0755 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return s, errors.New("invalid stock executable")
	}
	if on, _, e := mounted(live); e != nil || on {
		return s, errors.New("stock path has a mount")
	}
	hash, e := sha(live)
	if e != nil || hash != oldHash {
		return s, errors.New("stock hash mismatch")
	}
	i, e := readInstance()
	if e != nil {
		return s, e
	}
	a := i.Command
	if relay != nil {
		if e := relay.registration(i); e != nil {
			return s, e
		}
	} else if len(a) != 12 || a[0] != live || a[1] != "controller" || a[2] != "-net" || a[4] != "-state" || a[5] != "/tmp/wmesh-state.txt" || a[6] != "-status" || a[7] != status || a[8] != "-id" || a[10] != "-agents" || a[11] != "/etc/wmeshd/agents.txt" || !regexp.MustCompile("^[0-9a-f]{16}$").MatchString(a[3]) || !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(a[9]) || i.Env["WMESH_AP_MODE"] != "root" || len(i.Env) != 3 || i.Env["WMESH_BACKHAUL_4ADDR"] != "1" || (i.Env["WMESH_GPS"] != "1" && i.Env["WMESH_GPS"] != "0") || i.Respawn.Timeout != 5 || i.Respawn.Retry < 3 {
		return s, errors.New("unrecognized root registration or respawn policy")
	}
	t, e := checkPID(i, live, a)
	if e != nil {
		return s, e
	}
	s = spec{Relay: relay, Registration: i, Old: oldHash, New: newHash, Seconds: secs, OwnerPID: os.Getpid(), OldPID: i.PID, OldStart: t}
	if !fresh(s, time.Now().Add(-15*time.Second)) {
		return s, errors.New("baseline root status is stale or wrong")
	}
	_, s.OwnerStart, e = statPID(s.OwnerPID)
	if e != nil {
		return s, e
	}
	s.Base, e = os.MkdirTemp("/tmp", "cameshd-parent-controller-trial.")
	if e != nil {
		return s, e
	}
	if relay != nil {
		created, statErr := os.Lstat(s.Base)
		if statErr != nil {
			return s, statErr
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, removeRejectedRelayStage(s, created))
			}
		}()
	}
	if e = os.Chmod(s.Base, 0711); e != nil {
		return s, e
	}
	if e = os.Mkdir(s.private(""), 0700); e != nil {
		return s, e
	}
	f, e := os.Open(candidate)
	if e != nil {
		return s, e
	}
	defer f.Close()
	b, e := os.OpenFile(s.private("cameshd"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0500)
	if e != nil {
		return s, e
	}
	_, e = io.Copy(b, f)
	e = errors.Join(e, b.Close())
	if e != nil {
		return s, e
	}
	hash, e = sha(s.private("cameshd"))
	if e != nil || hash != newHash {
		return s, errors.New("staged candidate digest mismatch")
	}
	if relay != nil {
		if e = s.preflightRelay(); e != nil {
			return s, e
		}
	} else {
		out, e := exec.Command(s.private("cameshd"), "parent-capable", "root", "-admin-bindings", admin, "-agents", a[11], "-net", a[3], "-id", a[9]).CombinedOutput()
		if e != nil {
			return s, fmt.Errorf("candidate root commissioning preflight: %w: %s", e, out)
		}
	}
	if e = os.WriteFile(s.old(), nil, 0500); e != nil {
		return s, e
	}
	if e = os.WriteFile(s.launcher(), []byte(launcher(s)), 0555); e != nil {
		return s, e
	}
	if e = os.Chmod(s.launcher(), 0555); e != nil {
		return s, e
	}
	j, e := json.Marshal(s)
	if e != nil {
		return s, e
	}
	e = os.WriteFile(s.private("plan"), j, 0600)
	return s, e
}
func trial(candidate, oldHash, newHash string, secs int, relay *relaySpec) error {
	lock, e := os.OpenFile(trialLock, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	st, e := lock.Stat()
	if e != nil || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("invalid trial lock")
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return e
	}
	s, e := setup(candidate, oldHash, newHash, secs, relay)
	if e != nil {
		return e
	}
	fmt.Println("trial_dir=" + s.Base)
	log, e := os.OpenFile(s.private("watchdog.log"), os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer log.Close()
	cmd := exec.Command("/proc/self/exe", "watch", s.Base)
	cmd.ExtraFiles = []*os.File{lock}
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if e = cmd.Start(); e != nil {
		return e
	}
	for end := time.Now().Add(3 * time.Second); !exists(s.private("armed")); {
		if time.Now().After(end) {
			return errors.New("watchdog did not arm")
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer func() {
		if !exists(s.private("active")) {
			_ = write(s, "abort", "setup incomplete")
		}
	}()
	if e = bindRO(live, s.old()); e != nil {
		return e
	}
	if e = bindRO(s.launcher(), live); e != nil {
		return e
	}
	event(s, "launcher_bound")
	i, e := readInstance()
	if e != nil || !registrationEqual(i, s.Registration) || i.PID != s.OldPID {
		return errors.New("registered owner changed")
	}
	t, e := checkPID(i, s.old(), s.Registration.Command)
	if e != nil || t != s.OldStart {
		return errors.New("original process changed")
	}
	if s.Relay != nil {
		if e = s.verifyRelayState(i.PID); e != nil {
			return e
		}
		if e = s.verifyMarker(); e != nil {
			return e
		}
	}
	since := time.Now()
	if e = terminateOwned(s, i, s.old(), s.Registration.Command, t); e != nil {
		return e
	}
	event(s, "stock_term_requested")
	i, t, e = waitLive(s, true, since, 18*time.Second)
	if e != nil {
		return e
	}
	event(s, fmt.Sprintf("candidate_verified pid=%d start=%s status=fresh registration=original", i.PID, t))
	if e = write(s, "active", strconv.Itoa(i.PID)); e != nil {
		return e
	}
	fmt.Printf("candidate_verified pid=%d start=%s watchdog=%d\n", i.PID, t, cmd.Process.Pid)
	return nil
}
func main() {
	var e error
	if len(os.Args) == 3 && os.Args[1] == "watch" {
		var s spec
		name := os.Args[2]
		var b []byte
		b, e = os.ReadFile(filepath.Join(name, "private/plan"))
		if e == nil {
			e = json.Unmarshal(b, &s)
		}
		if e == nil {
			if s.Base != name {
				e = errors.New("invalid watchdog plan")
			} else {
				e = watch(s)
			}
		}
	} else {
		c := flag.String("candidate", "", "candidate ELF")
		o := flag.String("old-sha256", "", "stock ELF digest")
		n := flag.String("new-sha256", "", "candidate ELF digest")
		d := flag.Int("seconds", 45, "watchdog duration from arm")
		station := flag.String("relay-station", "", "measured single-link relay station")
		rootIP := flag.String("relay-root-ip", "", "independently verified root forwarding IPv4")
		sourceIP := flag.String("relay-source-ip", "", "independently measured station source IPv4")
		single := flag.Bool("relay-single-only", false, "require a single-only relay registration with no MLO or failover environment")
		marker := flag.String("relay-owner-marker", "", "optional independently commissioned fresh parent-owner file")
		flag.Parse()
		var relay *relaySpec
		if *single || *station != "" || *rootIP != "" || *sourceIP != "" || *marker != "" {
			relay = &relaySpec{SingleOnly: *single, Station: *station, RootIP: *rootIP, SourceIP: *sourceIP, Marker: *marker}
		}
		e = trial(*c, *o, *n, *d, relay)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
