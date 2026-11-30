//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

const legacy = "/usr/sbin/wmeshd"

var flags = []string{"-protocol-v3-experimental", "-auto-parent-experimental", "-remote-parent-proof-experimental", "-parent-admin-stations-file", mapping}

type instance struct {
	Running bool
	PID     int
	Command []string
	Env     map[string]string
	Respawn struct{ Threshold, Timeout, Retry int }
}

func ubus(action, payload string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "ubus", "call", "service", action, payload).Output()
}
func readInstance() (instance, error) {
	var out map[string]struct{ Instances map[string]instance }
	raw, err := ubus("list", `{"name":"wmeshd","verbose":true}`)
	if err != nil {
		return instance{}, err
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return instance{}, err
	}
	all := out["wmeshd"].Instances
	i, ok := all["instance1"]
	if len(out) != 1 || !ok || len(all) != 1 || i.Respawn.Timeout != 5 || i.Respawn.Retry < 3 {
		return instance{}, errors.New("unexpected controller registration")
	}
	return i, nil
}
func sameReg(x, y instance) bool {
	x.Running, y.Running = false, false
	x.PID, y.PID = 0, 0
	return reflect.DeepEqual(x, y)
}
func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}
func identityPID(i instance, exe string, argv []string) (string, error) {
	if !i.Running || i.PID < 2 {
		return "", errors.New("no live process")
	}
	dir := fmt.Sprintf("/proc/%d/", i.PID)
	b, err := os.ReadFile(dir + "stat")
	if err != nil {
		return "", err
	}
	idx := strings.LastIndexByte(string(b), ')')
	if idx < 0 {
		return "", errors.New("invalid stat")
	}
	f := strings.Fields(string(b[idx+1:]))
	if len(f) < 20 || f[1] != "1" || !sameFile(dir+"exe", exe) {
		return "", errors.New("wrong supervised process")
	}
	args, err := os.ReadFile(dir + "cmdline")
	if err != nil || !bytes.Equal(args, []byte(strings.Join(argv, "\x00")+"\x00")) {
		return "", errors.New("wrong supervised arguments")
	}
	return fmt.Sprintf("%d/%s", i.PID, f[19]), nil
}
func (p plan) temp(name string) string {
	return filepath.Join("/tmp", "cameshd-parent-persist."+p.Token, name)
}
func mounts(path string) (id, opts string, err error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return "", "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) > 5 && f[4] == path {
			if id != "" {
				return "", "", errors.New("stacked mount")
			}
			id, opts = f[0], ","+f[5]+","
		}
	}
	return
}
func bind(src, dst string) error {
	id, _, err := mounts(dst)
	if err != nil || id != "" {
		return errors.New("target already mounted")
	}
	if err = syscall.Mount(src, dst, "", syscall.MS_BIND, ""); err != nil {
		return err
	}
	if err = syscall.Mount("", dst, "", syscall.MS_BIND|syscall.MS_REMOUNT|syscall.MS_RDONLY|syscall.MS_NODEV|syscall.MS_NOSUID, ""); err != nil {
		return err
	}
	return nil
}
func (p plan) checkMount(s, d string) error {
	id, opts, err := mounts(d)
	if err != nil || id == "" || !strings.Contains(opts, ",ro,") || !sameFile(s, d) {
		return errors.New("owned read-only bind missing")
	}
	return nil
}
func (p plan) loadReg() (instance, error) {
	var r instance
	raw, err := os.ReadFile(p.path("registration"))
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	return r, err
}

type linkReport struct {
	ID      string `json:"id"`
	Stale   *bool  `json:"stale"`
	Reports uint64 `json:"reports"`
	Age     *int   `json:"report_age_s"`
}

func (p plan) status(r instance, since time.Time) ([]linkReport, error) {
	f, err := trustedOpen("/tmp/wmesh-status.json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() > 4<<20 || st.ModTime().Before(since) {
		return nil, errors.New("status predates current owner")
	}
	var s struct {
		At    time.Time
		Role  string
		ID    string `json:"node_id"`
		Net   string `json:"network_id"`
		Nodes []linkReport
	}
	if json.NewDecoder(f).Decode(&s) != nil || s.Role != "controller" || s.ID != r.Command[9] || s.Net != r.Command[3] || time.Since(s.At) > 10*time.Second || time.Until(s.At) > time.Second {
		return nil, errors.New("status identity or timestamp mismatch")
	}
	return s.Nodes, nil
}
func (p plan) fresh(r instance, since time.Time) bool {
	_, err := p.status(r, since)
	return err == nil
}
func (p plan) relayProgress(r instance, owner string) error {
	var m struct {
		Stations []struct {
			Node string `json:"node_id"`
		}
	}
	raw, err := os.ReadFile(mapping)
	if err != nil || json.Unmarshal(raw, &m) != nil || len(m.Stations) == 0 {
		return errors.New("commissioned members unavailable")
	}
	first := map[string]uint64{}
	cut := time.Now()
	for end := cut.Add(25 * time.Second); time.Now().Before(end); {
		if !p.timedOut() {
			id, err := p.live(r, true, cut)
			if err == nil && id != owner {
				return errors.New("candidate restarted while sampling enrolled relay reports")
			}
			if id == owner && err == nil {
				nodes, err := p.status(r, cut)
				if err == nil {
					have := map[string]uint64{}
					for _, n := range nodes {
						if n.Stale != nil && !*n.Stale && n.Age != nil && *n.Age >= 0 && *n.Age <= 10 && n.Reports > 0 {
							have[n.ID] = n.Reports
						}
					}
					advanced := true
					for _, sta := range m.Stations {
						count := have[sta.Node]
						if count == 0 || count <= first[sta.Node] || first[sta.Node] == 0 {
							advanced = false
						}
						if first[sta.Node] == 0 && count > 0 {
							first[sta.Node] = count
						}
					}
					if advanced {
						return nil
					}
				}
			}
		} else {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("fresh reports did not advance for every commissioned relay")
}
func (p plan) live(r instance, candidate bool, since time.Time) (string, error) {
	i, err := readInstance()
	if err != nil || !sameReg(r, i) {
		return "", errors.New("registration changed")
	}
	exe := legacy
	argv := r.Command
	if candidate {
		exe = binary
		argv = append([]string{exe}, r.Command[1:]...)
		argv = append(argv, flags...)
		if err = p.checkMount(p.temp("launcher"), legacy); err != nil {
			return "", err
		}
	}
	id, err := identityPID(i, exe, argv)
	if err != nil {
		return "", err
	}
	if !p.fresh(r, since) {
		return "", errors.New("no fresh controller status")
	}
	return id, nil
}
func (p plan) await(r instance, candidate bool, since time.Time, prior string) (string, error) {
	end := time.Now().Add(18 * time.Second)
	var observed string
	for time.Now().Before(end) {
		id, err := p.live(r, candidate, since)
		if err == nil && id != prior {
			if id != observed {
				observed = id
				since = time.Now()
				continue
			}
			return id, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "", errors.New("supervised handover did not verify")
}
func terminate(r instance, expected string, args []string, id string) error {
	i, err := readInstance()
	if err != nil || !sameReg(r, i) {
		return errors.New("registration changed before signal")
	}
	proc, err := os.FindProcess(i.PID)
	if err != nil {
		return err
	}
	defer proc.Release()
	holder, ok := any(proc).(interface{ WithHandle(func(uintptr)) error })
	if !ok || holder.WithHandle(func(uintptr) {}) != nil {
		return errors.New("kernel-backed pidfd required")
	}
	i2, err := readInstance()
	if err != nil || !sameReg(r, i2) || i.PID != i2.PID {
		return errors.New("process changed before signal")
	}
	confirmed, err := identityPID(i2, expected, args)
	if err != nil || confirmed != id {
		return errors.New("process identity changed before signal")
	}
	return proc.Signal(syscall.SIGTERM)
}
func candidateArgs(r instance) []string {
	args := append([]string{binary}, r.Command[1:]...)
	return append(args, flags...)
}
func safeArgs(i instance) bool {
	a := i.Command
	return len(a) == 12 && a[0] == legacy && a[1] == "controller" && a[2] == "-net" && regexp.MustCompile("^[0-9a-f]{16}$").MatchString(a[3]) &&
		a[4] == "-state" && a[5] == "/tmp/wmesh-state.txt" && a[6] == "-status" && a[7] == "/tmp/wmesh-status.json" && a[8] == "-id" &&
		regexp.MustCompile("^[0-9a-f]{32}$").MatchString(a[9]) && a[10] == "-agents" && a[11] == "/etc/wmeshd/agents.txt" && i.Env["WMESH_AP_MODE"] == "root"
}
func (p plan) activate(oldSHA string) error {
	if !hashPattern.MatchString(oldSHA) {
		return errors.New("stock SHA-256 required")
	}
	if !sameFile("/proc/self/ns/mnt", "/proc/1/ns/mnt") {
		return errors.New("not in procd mount namespace")
	}
	i, err := readInstance()
	if err != nil || !safeArgs(i) {
		return errors.New("unknown registration or root role")
	}
	h, err := identify(legacy)
	if err != nil || h.SHA != oldSHA || h.Mode != 0755 {
		return errors.New("stock ELF checksum/mode mismatch")
	}
	if err = p.checkWindow(); err != nil {
		return err
	}
	if err = check(mapping, p.Mapping); err != nil {
		return err
	}
	t, err := p.live(i, false, time.Now().Add(-12*time.Second))
	if err != nil {
		return err
	}
	args := []string{"parent-capable", "root", "-admin-bindings", mapping, "-agents", i.Command[11], "-net", i.Command[3], "-id", i.Command[9]}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err = exec.CommandContext(ctx, p.path("candidate"), args...).Run(); err != nil {
		return errors.New("candidate declined commissioned mapping")
	}
	if id, _, err := mounts(legacy); err != nil || id != "" {
		return errors.New("stock exec has an existing mount")
	}
	if err = os.Link(p.path("candidate"), binary); err != nil {
		return err
	}
	if err = syncDir(filepath.Dir(binary)); err != nil {
		return err
	}
	if err = writeOnce(p.path("stock.sha"), []byte(oldSHA), 0600); err != nil {
		return err
	}
	b, _ := json.Marshal(i)
	if err = writeOnce(p.path("registration"), b, 0600); err != nil {
		return err
	}
	if err = os.Mkdir(p.temp(""), 0711); err != nil {
		return err
	}
	if err = os.Chmod(p.temp(""), 0711); err != nil {
		return err
	}
	if err = writeOnce(p.temp("stock"), nil, 0755); err != nil {
		return err
	}
	var sh strings.Builder
	fmt.Fprintf(&sh, "#!/bin/sh\nif [ \"$PPID\" = 1 ] && [ \"$#\" = %d ]", len(i.Command)-1)
	for ix, x := range i.Command[1:] {
		fmt.Fprintf(&sh, " && [ \"%s\" = '%s' ]", "${"+strconv.Itoa(ix+1)+"}", x)
	}
	// safeArgs restricts every input interpolated into the generated shell.
	fmt.Fprintf(&sh, "; then\nexec %s \"$@\" %s\nfi\nexec %s \"$@\"\n", binary, strings.Join(flags, " "), p.temp("stock"))
	if err = writeOnce(p.temp("launcher"), []byte(sh.String()), 0555); err != nil {
		return err
	}
	if err = bind(legacy, p.temp("stock")); err != nil {
		return err
	}
	if err = p.checkMount(legacy, p.temp("stock")); err != nil {
		return err
	}
	if err = bind(p.temp("launcher"), legacy); err != nil {
		return err
	}
	var ids []string
	for _, target := range []string{legacy, p.temp("stock")} {
		id, _, err := mounts(target)
		if err != nil || id == "" {
			return errors.New("missing bound mount identity")
		}
		ids = append(ids, id)
	}
	if err = writeOnce(p.path("mount.ids"), []byte(strings.Join(ids, " ")), 0600); err != nil {
		return err
	}
	reg, err := readInstance()
	if err != nil || !sameReg(i, reg) {
		return errors.New("registration changed")
	}
	it, err := identityPID(reg, p.temp("stock"), reg.Command)
	if err != nil || it != t {
		return errors.New("stock owner changed")
	}
	since := time.Now()
	if err = terminate(i, p.temp("stock"), i.Command, it); err != nil {
		return err
	}
	t, err = p.await(i, true, since, it)
	if err != nil {
		return err
	}
	if err = p.checkWindow(); err != nil {
		return err
	}
	since = time.Now()
	if err = terminate(i, binary, candidateArgs(i), t); err != nil {
		return err
	}
	again, err := p.await(i, true, since, t)
	if err != nil {
		return err
	}
	if err = p.verifyFiles(false); err != nil {
		return err
	}
	return writeOnce(p.path("respawn.verified"), []byte(again), 0600)
}
