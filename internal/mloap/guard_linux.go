//go:build linux

package mloap

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const rollbackScript = `#!/bin/sh
set -eu
set +x
dir=$1; boot=$2; mld=$3; mld_mac=$4; bridge=$5; sysroot=$6; global=$7; wpa=$8; delay=$9
printf '%s\n' "$$" > "$dir/ready"
sleep "$delay"
[ -e "$dir/active" ] || exit 0
while [ -e "$dir/active" ]; do
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] || exit 2
    [ "$(cat "$sysroot/$mld/address" 2>/dev/null)" = "$mld_mac" ] || exit 2
    [ "$(basename "$(readlink "$sysroot/$mld/master" 2>/dev/null)")" = "$bridge" ] || exit 2
    done_all=1
    while IFS='|' read -r iface index mac phy radio; do
        [ -n "$iface" ] || continue
        [ "$(cat "$sysroot/$iface/ifindex" 2>/dev/null)" = "$index" ] || exit 2
        [ "$(cat "$sysroot/$iface/address" 2>/dev/null)" = "$mac" ] || exit 2
        [ "$(basename "$(readlink "$sysroot/$iface/phy80211" 2>/dev/null)")" = "$phy" ] || exit 2
        [ "$(basename "$(readlink "$sysroot/$radio/phy80211" 2>/dev/null)")" = "$phy" ] || exit 2
        [ "$(basename "$(readlink "$sysroot/$iface/master" 2>/dev/null)")" = "$mld" ] || exit 2
        sock="$(dirname "$(dirname "$global")")/hostapd-$radio/$iface"
        if [ -e "$sock" ]; then "$wpa" -g "$global" raw REMOVE "$iface" >/dev/null 2>&1 || :; fi
        [ ! -e "$sock" ] || done_all=0
    done < "$dir/guard.links"
    if [ "$done_all" = 1 ]; then rm -f "$dir/active"; exit 0; fi
    sleep 2
done
`

type localGuard struct {
	dir string
	pid int
}

func (g *localGuard) Verify() error {
	if g == nil || g.pid <= 0 ||
		readValue(filepath.Join(g.dir, "ready")) != strconv.Itoa(g.pid) ||
		readValue(filepath.Join(g.dir, "active")) == "" ||
		syscall.Kill(g.pid, 0) != nil {
		return errors.New("mloap: detached rollback guard is not armed")
	}
	return nil
}

func (g *localGuard) Disarm() error {
	if g == nil || g.pid <= 0 {
		return errors.New("mloap: no rollback guard")
	}
	if err := os.Remove(filepath.Join(g.dir, "active")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The detached watcher exits when its bounded sleep ends. Killing a saved
	// PID here could hit a reused PID if the watcher already exited.
	return nil
}

// ArmRollback starts a detached shell watcher from the private staged
// directory. The watcher binds removal to the current boot and exact owned
// VIF indices/MACs, and retries BSS REMOVE until both sockets disappear.
// The script never deletes or downs a netdev. It stays armed if cleanup fails.
func (o *LinuxOps) ArmRollback(p Profile, names []string, deadline time.Time) (Guard, error) {
	if o == nil || o.stagedDir == "" || deadline.IsZero() ||
		len(names) != len(p.Links) || o.VerifyOwned(p) != nil {
		return nil, ErrLinuxOwnership
	}
	delay := int(time.Until(deadline).Seconds()) + 1
	if delay < 1 || delay > 181 {
		return nil, ErrTrial
	}
	wpa, err := exec.LookPath("wpa_cli")
	if err != nil {
		return nil, err
	}
	wpa, err = filepath.EvalSymlinks(wpa)
	if err != nil {
		return nil, err
	}
	wpaInfo, err := os.Lstat(wpa)
	if err != nil || !wpaInfo.Mode().IsRegular() || wpaInfo.Mode().Perm()&0111 == 0 {
		return nil, ErrLinuxOwnership
	}
	wpaOwner, ok := wpaInfo.Sys().(*syscall.Stat_t)
	if !ok || wpaOwner.Uid != 0 {
		return nil, ErrLinuxOwnership
	}
	var lines strings.Builder
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		var owner *OwnerLink
		for j := range o.manifest.Links {
			if o.manifest.Links[j].Link.Interface == name {
				owner = &o.manifest.Links[j]
				break
			}
		}
		if owner == nil || !validToken(owner.Link.Interface, 15) ||
			!validToken(owner.Link.Radio, 15) || !validToken(owner.Phy, 15) {
			return nil, ErrLinuxOwnership
		}
		fmt.Fprintf(&lines, "%s|%d|%s|%s|%s\n", name, owner.IfIndex,
			macString(owner.Link.BSSID), owner.Phy, owner.Link.Radio)
	}
	scriptPath := filepath.Join(o.stagedDir, "rollback.sh")
	linksPath := filepath.Join(o.stagedDir, "guard.links")
	if err := os.WriteFile(scriptPath, []byte(rollbackScript), 0600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(linksPath, []byte(lines.String()), 0600); err != nil {
		return nil, err
	}
	activePath := filepath.Join(o.stagedDir, "active")
	if err := os.WriteFile(activePath, []byte(o.manifest.BootID+"\n"), 0600); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(filepath.Join(o.stagedDir, "guard.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = os.Remove(activePath)
		return nil, err
	}
	defer log.Close()
	cmd := exec.Command("/bin/sh", scriptPath, o.stagedDir, o.manifest.BootID,
		o.manifest.MLDInterface, macString(o.manifest.MLDAddress), o.manifest.Bridge,
		o.SysRoot, o.GlobalSocket, wpa, strconv.Itoa(delay))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, log, log
	if err := cmd.Start(); err != nil {
		_ = os.Remove(activePath)
		return nil, err
	}
	g := &localGuard{dir: o.stagedDir, pid: cmd.Process.Pid}
	_ = cmd.Process.Release()
	for i := 0; i < 40; i++ {
		if g.Verify() == nil {
			return g, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return g, errors.New("mloap: rollback guard readiness timeout")
}

var _ Guard = (*localGuard)(nil)
