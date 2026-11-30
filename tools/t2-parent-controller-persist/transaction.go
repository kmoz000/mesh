//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	base     = "/etc/wmeshd/parent-controller-transition"
	service  = "/etc/init.d/wmeshd"
	config   = "/etc/config/wmesh"
	binary   = "/usr/sbin/cameshd"
	mapping  = "/etc/wmeshd/admin-stations.json"
	bootLink = "/etc/rc.d/S99wmeshd"
)

var tokenPattern = regexp.MustCompile("^[a-f0-9]{16}$")
var hashPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type plan struct {
	Token, Boot                                                            string
	Deadline                                                               int64 // seconds since boot, CLOCK_BOOTTIME
	OldInit, NewInit, OldConfig, NewConfig, Candidate, Mapping, Dispatcher fileID
}

func (p plan) path(name string) string { return filepath.Join(base, name) }

func bootID() string {
	raw, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(raw))
}
func bootSeconds() (int64, error) {
	var info syscall.Sysinfo_t
	err := syscall.Sysinfo(&info)
	return int64(info.Uptime), err
}

func assertDir(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return fmt.Errorf("untrusted directory: %s", path)
	}
	return nil
}

func takeLock() (*os.File, error) {
	fd, err := syscall.Open(filepath.Join(base, "lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "transaction lock")
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("transaction lock busy")
	}
	return f, nil
}

func (p plan) checkWindow() error {
	now, err := bootSeconds()
	if err != nil || bootID() != p.Boot || now >= p.Deadline {
		return errors.New("transaction expired or boot changed")
	}
	return nil
}

func (p plan) stageUCI() error {
	stage := p.path("uci")
	if err := os.Mkdir(stage, 0700); err != nil {
		return err
	}
	delta := p.path("delta")
	if err := os.Mkdir(delta, 0700); err != nil {
		return err
	}
	work := filepath.Join(stage, "wmesh")
	if err := publish(p.path("original.config"), work, p.OldConfig, nil); err != nil {
		return err
	}
	call := func(args ...string) (string, error) {
		out, err := exec.Command("uci", append([]string{"-c", stage, "-P", delta, "-q"}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	out, err := exec.Command("uci", "changes", "wmesh").Output()
	if err != nil || len(bytes.TrimSpace(out)) != 0 {
		return errors.New("pending UCI changes")
	}
	role, err := call("get", "wmesh.global.role")
	if err != nil || role != "root" {
		return errors.New("root UCI required")
	}
	enabled, _ := call("get", "wmesh.global.enabled")
	if enabled != "1" {
		return errors.New("root daemon disabled")
	}
	for _, key := range []string{"backhaul_route_service", "native_demand_enabled", "parent_degraded_trials"} {
		value, _ := call("get", "wmesh.global."+key)
		if value != "" && value != "0" {
			return errors.New("conflicting service or actor configured")
		}
	}
	for _, key := range []string{"qsdk_tdma_radios", "parent_station_bindings"} {
		value, _ := call("get", "wmesh.global."+key)
		if value != "" {
			return errors.New("existing RF mutation or conflicting binding source")
		}
	}
	adm, _ := call("get", "wmesh.global.parent_admin_station_bindings")
	if adm != "" && adm != mapping {
		return errors.New("different administrative binding configured")
	}
	for _, entry := range []string{"daemon_bin=" + binary, "parent_mode=capable"} {
		if _, err := call("set", "wmesh.global."+entry); err != nil {
			return errors.New("could not stage UCI")
		}
	}
	export := func(dir, save string) ([]byte, error) {
		return exec.Command("uci", "-c", dir, "-P", save, "-S", "-n", "export", "wmesh").Output()
	}
	raw, err := export(stage, delta)
	header := []byte("package wmesh\n")
	if err != nil || !bytes.HasPrefix(raw, header) {
		return errors.New("unexpected staged UCI export")
	}
	final := p.path("final")
	empty := p.path("clean-save")
	if err = os.Mkdir(final, 0700); err != nil {
		return err
	}
	if err = os.Mkdir(empty, 0700); err != nil {
		return err
	}
	if err = writeOnce(filepath.Join(final, "wmesh"), raw[len(header):], p.OldConfig.Mode); err != nil {
		return err
	}
	actual, err := export(final, empty)
	if err != nil || !bytes.Equal(raw, actual) {
		return errors.New("materialized UCI differs from intended configuration")
	}
	return nil
}

func verifyBootLink() error {
	st, err := os.Lstat(bootLink)
	if err != nil || st.Mode()&os.ModeSymlink == 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("stock S99 service link unavailable")
	}
	target, err := os.Readlink(bootLink)
	if err != nil || (target != "../init.d/wmeshd" && target != service) || !sameFile(bootLink, service) {
		return errors.New("stock S99 link target changed")
	}
	return nil
}

// The durable decision precedes UCI exposure. Until it exists even S98 reads
// the original configuration. Install the final init last; an interrupted
// earlier step still enters our dispatcher on the next ordinary boot.
func (p plan) complete() error {
	decision, err := os.ReadFile(p.path("decision"))
	if err != nil {
		return err
	}
	for _, k := range []struct {
		src, dst string
		old, new fileID
	}{{"final/wmesh", config, p.OldConfig, p.NewConfig}, {"candidate.init", service, p.Dispatcher, p.NewInit}} {
		have, err := identify(k.dst)
		if err != nil {
			return err
		}
		if have == k.new {
			continue
		}
		if err = publish(p.path(k.src), k.dst, k.new, &k.old); err != nil {
			return err
		}
	}
	if err := p.verifyFiles(true); err != nil {
		return err
	}
	if exists(p.path("committed")) {
		return nil
	}
	return writeOnce(p.path("committed"), decision, 0600)
}
func (p plan) restoreStartup() error {
	for _, k := range []struct {
		src, dst string
		old, new fileID
	}{
		{"original.config", config, p.OldConfig, p.NewConfig}, {"original.init", service, p.OldInit, p.Dispatcher},
	} {
		have, err := identify(k.dst)
		if err != nil {
			return err
		}
		if have == k.old {
			continue
		}
		if have != k.new {
			return errors.New("foreign startup change; retaining rollback state")
		}
		if err := publish(p.path(k.src), k.dst, k.old, &k.new); err != nil {
			return err
		}
	}
	return nil
}

func (p plan) verifyFiles(published bool) error {
	if err := verifyBootLink(); err != nil {
		return err
	}
	initID, configID := p.Dispatcher, p.OldConfig
	if published {
		initID, configID = p.NewInit, p.NewConfig
	}
	for _, v := range []struct {
		path string
		id   fileID
	}{{service, initID}, {config, configID}, {p.path("candidate.init"), p.NewInit}, {p.path("final/wmesh"), p.NewConfig}, {binary, p.Candidate}, {mapping, p.Mapping}, {p.path("original.config"), p.OldConfig}, {p.path("original.init"), p.OldInit}} {
		if err := check(v.path, v.id); err != nil {
			return err
		}
	}
	return nil
}

func readPlan(token string) (plan, error) {
	var p plan
	if !tokenPattern.MatchString(token) {
		return p, errors.New("invalid transaction token")
	}
	if err := assertDir(base); err != nil {
		return p, err
	}
	raw, err := os.ReadFile(filepath.Join(base, "plan.json"))
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(raw, &p); err != nil || p.Token != token {
		return p, errors.New("transaction token mismatch")
	}
	return p, nil
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func sameDispatcher(token string) bool {
	p := plan{Token: token}
	b, e := os.ReadFile(service)
	return e == nil && bytes.Equal(b, p.bootHook())
}
func prepare(args []string) (retErr error) {
	// token, staged ELF, staged init, candidate SHA, new init SHA, stock init
	// SHA, stock UCI SHA, commissioned mapping SHA.
	if len(args) != 9 || !tokenPattern.MatchString(args[0]) {
		return errors.New("prepare needs token, staged ELF/init and six SHA-256 values (including independently rendered config)")
	}
	for _, h := range args[3:] {
		if !hashPattern.MatchString(h) {
			return errors.New("invalid expected SHA-256")
		}
	}
	for _, dir := range []string{"/etc/wmeshd", "/etc/init.d", "/etc/config", "/usr/sbin"} {
		if err := assertDir(dir); err != nil {
			return err
		}
	}
	for _, name := range []string{binary, base} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return errors.New("transaction path already present")
		}
	}
	if err := verifyBootLink(); err != nil {
		return err
	}
	shared, err := trialLock()
	if err != nil {
		return err
	}
	defer shared.Close()
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}
	var disk syscall.Statfs_t
	if err = syscall.Statfs("/etc/wmeshd", &disk); err != nil {
		return err
	}
	var need int64 = 1024 * 1024
	for _, f := range []string{args[1], selfPath, args[2], args[2], config, config, config, config, service} {
		st, err := os.Stat(f)
		if err != nil {
			return err
		}
		need += st.Size()
	}
	if int64(disk.Bavail)*int64(disk.Bsize) < need {
		return errors.New("insufficient overlay space for enlisted files and rollback")
	}
	if err := os.Mkdir(base, 0700); err != nil {
		return err
	}
	// Until S14 is visible this private directory was created exclusively by this
	// process, and no live files or mounts can have been changed.
	defer func() {
		if retErr != nil && !exists(filepath.Join(base, "watch.ready")) && !sameDispatcher(args[0]) {
			_ = os.RemoveAll(base)
			_ = syncDir(filepath.Dir(base))
		}
	}()
	lock, err := takeLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	now, err := bootSeconds()
	if err != nil {
		return err
	}
	p := plan{Token: args[0], Boot: bootID(), Deadline: now + 240}
	if len(p.Boot) != 36 {
		return errors.New("could not pin boot")
	}
	for i, f := range []struct {
		src, name string
		dst       *fileID
	}{
		{args[1], "candidate", &p.Candidate}, {args[2], "candidate.init", &p.NewInit}, {service, "original.init", &p.OldInit},
		{config, "original.config", &p.OldConfig}, {mapping, "", &p.Mapping},
	} {
		id, err := identify(f.src)
		if err != nil {
			return err
		}
		if id.SHA != args[3+i] {
			return errors.New("input differs from independently supplied SHA-256")
		}
		if i < 2 {
			id.Mode = 0755
		}
		*f.dst = id
		if f.name != "" {
			if err := publish(f.src, p.path(f.name), id, nil); err != nil {
				return err
			}
		}
	}
	if err := p.stageUCI(); err != nil {
		return err
	}
	p.NewConfig, err = identify(p.path("final/wmesh"))
	if err != nil {
		return err
	}
	if p.NewConfig.SHA != args[8] {
		return errors.New("materialized configuration differs from independently rendered SHA-256")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	own, err := identify(self)
	if err != nil {
		return err
	}
	own.Mode = 0700
	if err := publish(self, p.path("persist"), own, nil); err != nil {
		return err
	}
	if err = writeOnce(p.path("dispatcher"), p.bootHook(), 0755); err != nil {
		return err
	}
	p.Dispatcher, err = identify(p.path("dispatcher"))
	if err != nil {
		return err
	}
	buf, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err = writeOnce(p.path("plan.json"), buf, 0600); err != nil {
		return err
	}
	// All rollback inputs and the parent directory entry must be durable
	// before the trusted service entry point changes.
	if err = syncDir(filepath.Dir(base)); err != nil {
		return err
	}
	watch := exec.Command(p.path("persist"), "watch", p.Token)
	watch.ExtraFiles = []*os.File{shared}
	watch.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = watch.Start(); err != nil {
		return err
	}
	if err = watch.Process.Release(); err != nil {
		return err
	}
	end := time.Now().Add(5 * time.Second)
	for !exists(p.path("watch.ready")) && time.Now().Before(end) {
		time.Sleep(50 * time.Millisecond)
	}
	if !exists(p.path("watch.ready")) {
		return errors.New("independent watchdog unavailable")
	}
	return publish(p.path("dispatcher"), service, p.Dispatcher, &p.OldInit)
}
