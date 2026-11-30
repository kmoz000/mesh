// A private, temporary QSDK trial owner. Closing its one nl80211 socket
// releases just its own station interfaces, even before their receipt exists.
package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/nl80211"
)

const parent = "wmbhmld0"
const vendorIW = "5d0fc3982d12c3927325ce24e7c5c9312a9ac3eff4bc3af2249ba0696ce7b8be"

func value(file string) (string, error) {
	b, e := os.ReadFile(file)
	return strings.TrimSpace(string(b)), e
}

func publish(name, data string) error {
	f, e := os.CreateTemp(".", ".receipt.")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = fmt.Fprintln(f, data)
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Link(f.Name(), name)
}

func processStart(pid int) (string, error) {
	s, e := value(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return "", e
	}
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return "", errors.New("invalid proc stat")
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return "", errors.New("missing process start")
	}
	return f[19], nil
}

// A stopped holder can retain its socket indefinitely. Pin the pidfd before
// checking the executable, boot-local start time and private working directory.
func stop() error {
	if _, err := os.Lstat("stop-station"); err != nil {
		return errors.New("member lease is not closing")
	}
	current, err := value("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	recorded, err := value("boot_id")
	if err != nil || recorded != current {
		return errors.New("member lease boot changed")
	}
	identity, e := value("socket.pid")
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	f := strings.Fields(identity)
	if len(f) != 2 {
		return errors.New("invalid holder identity")
	}
	pid, e := strconv.Atoi(f[0])
	if e != nil || pid <= 1 {
		return errors.New("invalid holder PID")
	}
	p, e := os.FindProcess(pid)
	if errors.Is(e, os.ErrProcessDone) {
		return nil
	}
	if e != nil {
		return e
	}
	defer p.Release()
	handle, ok := any(p).(interface{ WithHandle(func(uintptr)) error })
	if !ok {
		return errors.New("pidfd unavailable")
	}
	if e := handle.WithHandle(func(uintptr) {}); e != nil {
		if errors.Is(e, os.ErrProcessDone) {
			return nil
		}
		return e
	}
	t, e := processStart(pid)
	if os.IsNotExist(e) || e == nil && t != f[1] {
		return nil
	}
	if e != nil {
		return e
	}
	for _, v := range []struct{ actual, expected string }{{"exe", "holder"}, {"cwd", "."}} {
		a, e := os.Stat(fmt.Sprintf("/proc/%d/%s", pid, v.actual))
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		b, e := os.Stat(v.expected)
		if e != nil || !os.SameFile(a, b) {
			return errors.New("holder identity changed")
		}
	}
	cmd, e := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	args := strings.Split(string(cmd), "\x00")
	if len(args) != 3 || args[1] != "hold" {
		return errors.New("holder command changed")
	}
	e = p.Kill()
	if errors.Is(e, os.ErrProcessDone) {
		return nil
	}
	return e
}

func parentOK() error {
	expected, e := value("parent.identity")
	if e != nil {
		return e
	}
	d := "/sys/class/net/" + parent
	i, e := value(d + "/ifindex")
	if e != nil {
		return e
	}
	m, e := value(d + "/address")
	if e != nil {
		return e
	}
	phy, e := value(d + "/phy80211/name")
	if e != nil || phy != "mld-phy0" || expected != i+":"+m+":"+phy {
		return errors.New("retained MLD parent changed")
	}
	return nil
}

func hold() error {
	buf, e := os.ReadFile("/usr/sbin/iw")
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(buf)) != vendorIW {
		return errors.New("unqualified QSDK iw ABI")
	}
	// Publish before taking the creation lock. A suspended owner can then
	// always be identified, or it has never entered the mutation section.
	t, e := processStart(os.Getpid())
	if e != nil {
		return e
	}
	if e := publish("socket.pid", fmt.Sprintf("%d %s", os.Getpid(), t)); e != nil {
		return e
	}
	lock, e := os.OpenFile("socket.lock", os.O_RDWR, 0)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return e
	}
	// Cleanup creates stop-station before fencing this lock. A late launcher
	// must never create anything after cleanup has verified both names absent.
	if _, e := os.Lstat("stop-station"); !os.IsNotExist(e) {
		return errors.New("lease already closed")
	}
	b, e := value("boot_id")
	if e != nil {
		return e
	}
	now, e := value("/proc/sys/kernel/random/boot_id")
	if e != nil || b != now {
		return errors.New("boot changed")
	}
	dueText, e := value("deadline")
	if e != nil {
		return e
	}
	due, e := strconv.ParseInt(dueText, 10, 64)
	if e != nil {
		return e
	}
	var si syscall.Sysinfo_t
	if e := syscall.Sysinfo(&si); e != nil {
		return e
	}
	seconds := due - int64(si.Uptime)
	if seconds < 1 || seconds > 180 {
		return errors.New("invalid lease deadline")
	}
	end := time.Now().Add(time.Duration(seconds) * time.Second)
	c, e := nl80211.Open()
	if e != nil {
		return e
	}
	defer c.Close()
	for _, m := range []struct {
		name string
		phy  int
	}{{"cml5", 2}, {"cml6", 4}} {
		if e := parentOK(); e != nil {
			return e
		}
		if _, e := os.Lstat("stop-station"); !os.IsNotExist(e) {
			return errors.New("lease closing")
		}
		it, mac, e := c.NewOwnedQSDKMLDStation(m.phy, m.name, parent)
		if e != nil {
			return e
		}
		if mac == [6]byte{} || mac[0]&1 != 0 {
			return errors.New("invalid kernel-assigned MAC")
		}
		d := "/sys/class/net/" + m.name
		idx, e := value(d + "/ifindex")
		if e != nil || idx != strconv.Itoa(it.Ifindex) {
			return errors.New("member index changed")
		}
		actualMAC, e := value(d + "/address")
		if e != nil || actualMAC != net.HardwareAddr(mac[:]).String() {
			return errors.New("member MAC changed")
		}
		phy, e := value(d + "/phy80211/name")
		if e != nil || phy != fmt.Sprintf("phy%d", m.phy) {
			return errors.New("member PHY changed")
		}
		for _, p := range []struct{ link, dest string }{{d + "/master", "/sys/class/net/" + parent}, {"/sys/class/net/" + parent + "/lower_" + m.name, d}} {
			l, e := os.Stat(p.link)
			if e != nil {
				return e
			}
			t, e := os.Stat(p.dest)
			if e != nil || !os.SameFile(l, t) {
				return errors.New("member retained-parent mismatch")
			}
		}
		if e := parentOK(); e != nil {
			return e
		}
		if e := publish(m.name+".identity", idx+":"+actualMAC+":"+phy); e != nil {
			return e
		}
	}
	if e := publish("socket.ready", "1"); e != nil {
		return e
	}
	time.Sleep(time.Until(end))
	return nil
}
func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	dir, e := os.Getwd()
	if e != nil || !strings.HasPrefix(dir, "/tmp/") || filepath.Base(os.Args[0]) != "holder" {
		os.Exit(2)
	}
	st, e := os.Stat(".")
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "hold":
		err = hold()
	case "stop":
		err = stop()
	default:
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
