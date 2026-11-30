//go:build linux

// Root-only OpenWrt transaction. An existing procd registration keeps using
// the owned file bind until reboot or a separate normal service start.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func mustStockHash(p plan) string { b, _ := os.ReadFile(p.path("stock.sha")); return string(b) }
func (p plan) removeCandidate() error {
	_, err := os.Lstat(binary)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !sameFile(binary, p.path("candidate")) {
		return errors.New("foreign candidate inode; retaining state")
	}
	if err = check(binary, p.Candidate); err != nil {
		return err
	}
	if err = os.Remove(binary); err != nil {
		return err
	}
	return syncDir(filepath.Dir(binary))
}
func (p plan) rollback(boot bool) error {
	if exists(p.path("decision")) {
		return p.complete()
	}
	if err := check(config, p.OldConfig); err != nil {
		return err
	}
	if !boot && exists(p.path("registration")) {
		r, err := p.loadReg()
		if err != nil {
			return err
		}
		id, _, err := mounts(legacy)
		if err != nil {
			return err
		}
		if id != "" {
			if !sameFile(p.temp("launcher"), legacy) {
				return errors.New("foreign launcher mount")
			}
			if err = syscall.Unmount(legacy, syscall.MNT_DETACH); err != nil {
				return err
			}
		}
		i, err := readInstance()
		if err != nil || !sameReg(r, i) {
			return errors.New("registration changed; retaining recovery state")
		}
		sha, err := os.ReadFile(p.path("stock.sha"))
		if err != nil {
			return err
		}
		old, err := identify(legacy)
		if err != nil || old.SHA != string(sha) {
			return errors.New("stock ELF mismatch")
		}
		since := time.Now().Add(-12 * time.Second)
		if i.Running {
			if _, err = identityPID(i, legacy, r.Command); err != nil {
				args := append([]string{binary}, r.Command[1:]...)
				args = append(args, flags...)
				verified, err := identityPID(i, binary, args)
				if err != nil {
					return errors.New("unexpected process during rollback")
				}
				since = time.Now()
				if err = terminate(r, binary, args, verified); err != nil {
					return err
				}
			}
		}
		if _, err = p.await(r, false, since, ""); err != nil {
			return err
		}
		id, _, err = mounts(p.temp("stock"))
		if err != nil {
			return err
		}
		if id != "" {
			if !sameFile(legacy, p.temp("stock")) {
				return errors.New("foreign backup mount")
			}
			if err = syscall.Unmount(p.temp("stock"), syscall.MNT_DETACH); err != nil {
				return err
			}
		}
	}
	if err := p.removeCandidate(); err != nil {
		return err
	}
	if err := p.restoreStartup(); err != nil {
		return err
	}
	if !exists(p.path("rolled-back")) {
		return writeOnce(p.path("rolled-back"), []byte("restored\n"), 0600)
	}
	return nil
}
func (p plan) timedOut() bool { return p.checkWindow() != nil || exists(p.path("abort")) }

func trialLock() (*os.File, error) {
	global, err := os.OpenFile("/tmp/.cameshd-parent-controller-trial.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}

	st, err := global.Stat()
	if err != nil || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		global.Close()
		return nil, errors.New("unsafe shared trial lock")
	}
	if err = syscall.Flock(int(global.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		global.Close()
		return nil, errors.New("another root trial holds controller guard")
	}
	return global, nil
}
func (p plan) watch() error {
	global := os.NewFile(3, "shared root control guard")
	if global == nil || !sameFile("/proc/self/fd/3", "/tmp/.cameshd-parent-controller-trial.lock") {
		return errors.New("shared controller guard was not inherited")
	}
	defer global.Close()
	if err := writeOnce(p.path("watch.ready"), []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
		return err
	}
	var applied bool
	for !p.timedOut() {
		if exists(p.path("committed")) || exists(p.path("rolled-back")) {
			return nil
		}
		action := ""
		if !applied && exists(p.path("request")) {
			action = "apply"
			applied = true
		} else if applied && exists(p.path("commit.request")) {
			action = "finalize"
		}
		if action != "" {
			cmd := exec.Command(p.path("persist"), action, p.Token)
			log, err := os.OpenFile(p.path(action+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				break
			}
			cmd.Stdout, cmd.Stderr = log, log
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				log.Close()
				break
			}
			log.Close()
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			ticker := time.NewTicker(100 * time.Millisecond)
			var e error
		wait:
			for {
				select {
				case e = <-done:
					break wait
				case <-ticker.C:
					if p.timedOut() {
						// The process group leader is our child and has not been reaped.
						// No child can submit delayed service registration changes.
						_ = cmd.Process.Kill()
						e = <-done
						break wait
					}
				}
			}
			ticker.Stop()
			if e != nil {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	for {
		if exists(p.path("committed")) {
			return nil
		}
		lock, err := takeLock()
		if err == nil {
			err = p.rollback(false)
			lock.Close()
			if err == nil {
				return nil
			}
		}
		time.Sleep(time.Second)
	}
}
func run(args []string) error {
	if os.Geteuid() != 0 || len(args) < 2 {
		return errors.New("root and transaction token required")
	}
	switch args[0] {
	case "prepare":
		return prepare(args[1:])
	}
	p, err := readPlan(args[1])
	if err != nil {
		return err
	}
	switch args[0] {
	case "watch":
		return p.watch()
	case "activate":
		if len(args) != 3 || !hashPattern.MatchString(args[2]) {
			return errors.New("activate needs verified legacy ELF checksum")
		}
		if err = p.checkWindow(); err != nil {
			return err
		}
		return writeOnce(p.path("request"), []byte(args[2]), 0600)
	case "abort":
		if exists(p.path("decision")) || exists(p.path("rolled-back")) {
			return errors.New("transaction already decided")
		}
		return writeOnce(p.path("abort"), []byte("requested\n"), 0600)
	case "commit":
		if err = p.checkWindow(); err != nil {
			return err
		}
		if !exists(p.path("respawn.verified")) {
			return errors.New("second respawn is not yet verified")
		}
		if err = writeOnce(p.path("commit.request"), []byte("commit requested"), 0600); err != nil && !os.IsExist(err) {
			return err
		}
		for !p.timedOut() && !exists(p.path("rolled-back")) {
			if exists(p.path("committed")) {
				return nil
			}
			time.Sleep(150 * time.Millisecond)
		}
		return errors.New("commit was not recorded")
	case "apply", "finalize", "service-entry", "retire":
	default:
		return errors.New("unknown action")
	}
	lock, err := takeLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	if args[0] == "retire" {
		return p.retire()
	}
	if args[0] == "service-entry" {
		if len(args) < 3 {
			return errors.New("missing service action")
		}
		if exists(p.path("decision")) {
			err = p.complete()
		} else if p.Boot != bootID() {
			err = p.rollback(true)
		} else {
			return errors.New("controller rollout owns service startup until its decision")
		}
		if err != nil {
			return err
		}
		lock.Close()
		return syscall.Exec(service, append([]string{service}, args[2:]...), os.Environ())
	}
	if err = p.checkWindow(); err != nil {
		return err
	}
	if exists(p.path("abort")) || exists(p.path("rolled-back")) || exists(p.path("committed")) {
		return errors.New("transaction closed")
	}
	if args[0] == "apply" || args[0] == "finalize" {
		w, err := os.ReadFile(p.path("watch.ready"))
		if err != nil || string(w) != fmt.Sprint(os.Getppid()) {
			return errors.New("apply requires its transaction watchdog parent")
		}
	}
	if args[0] == "apply" {
		raw, err := os.ReadFile(p.path("request"))
		if err != nil {
			return err
		}
		return p.activate(strings.TrimSpace(string(raw)))
	}
	if err = p.verifyFiles(false); err != nil {
		return err
	}
	r, err := p.loadReg()
	if err != nil {
		return err
	}
	observed, err := p.live(r, true, time.Now().Add(-12*time.Second))
	if err != nil {
		return err
	}
	receipt, err := os.ReadFile(p.path("respawn.verified"))
	if err != nil || string(receipt) != observed {
		return errors.New("current PID differs from verified second respawn")
	}
	if err = p.relayProgress(r, observed); err != nil {
		return err
	}
	ids, err := os.ReadFile(p.path("mount.ids"))
	if err != nil {
		return err
	}
	liveID, _, err := mounts(legacy)
	if err != nil {
		return err
	}
	oldID, options, err := mounts(p.temp("stock"))
	if err != nil || !strings.Contains(options, ",ro,") || liveID+" "+oldID != string(ids) {
		return errors.New("mount identity changed")
	}
	if err = check(p.temp("stock"), fileID{SHA: mustStockHash(p), Mode: 0755}); err != nil {
		return err
	}
	if err = p.checkWindow(); err != nil {
		return err
	}
	if p.timedOut() {
		return errors.New("abort or expiry before commit")
	}
	if err = writeOnce(p.path("decision"), []byte(observed+"\n"), 0600); err != nil {
		return err
	}
	return p.complete()
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
