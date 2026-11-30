package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/qsdk/tdma"
)

var qsdkRadio = regexp.MustCompile(`^wifi(0|[1-9][0-9]?)$`)
var qsdkSpeedRange = regexp.MustCompile(`(?m)^\s*limit speed\[([0-9]+)~([0-9]+)\]:`)

type quotaState struct {
	Identity     string
	Live, Policy tdma.Config
	Expected     uint16
	Min, Max     int
	Empty        bool
}
type quotaReceipt struct {
	Identity string
	Old, New tdma.Config
}

func quotaTuple(c tdma.Config) string {
	on := 0
	if c.Enabled {
		on = 1
	}
	return fmt.Sprintf("%d %d %d %d %d %d", on, c.GroupPolicy, c.LimitMbps, c.SlotMS, c.GuardMS, c.SlotCount)
}

func quotaPolicy(s string) (tdma.Config, error) {
	f := strings.Fields(s)
	if len(f) != 6 {
		return tdma.Config{}, errors.New("wireless TDMA policy must be a six-field tuple")
	}
	decoded := fmt.Sprintf("tdma switch: %s\ngroup policy: %s\nlimit speed: %s Mbps\ntime slot: %s ms\nguard: %s ms\ntime slot cnt: %s", f[0], f[1], f[2], f[3], f[4], f[5])
	return tdma.ParseConfig(decoded)
}

func quotaTarget(s quotaState) (tdma.Config, error) {
	p := s.Policy
	p.LimitMbps = s.Live.LimitMbps
	if !p.Enabled || p.GroupPolicy != 0 || p != s.Live {
		return tdma.Config{}, errors.New("operator and driver scheduling profiles must match and use enabled ungrouped TDMA")
	}
	if s.Min < 1 || s.Max < s.Min || s.Max > 10240 || int(p.LimitMbps) < s.Min || int(p.LimitMbps) > s.Max {
		return tdma.Config{}, errors.New("driver rate bounds unavailable or inconsistent")
	}
	n := min(int(s.Policy.LimitMbps), s.Max)
	if n < s.Min {
		return tdma.Config{}, errors.New("operator ceiling below driver's minimum")
	}
	p.LimitMbps = uint16(n)
	return p, nil
}

// Each entry explicitly delegates a particular live baseline (wifiN:Mbps).
// An unexpected manual cap remains outside the policy even on a managed radio.
func quotaBaseline(entries, radio string) (uint16, error) {
	var found uint16
	for _, entry := range strings.Fields(entries) {
		name, raw, ok := strings.Cut(entry, ":")
		n, err := strconv.Atoi(raw)
		if !ok || !qsdkRadio.MatchString(name) || err != nil || n < 1 || n > 10240 || strconv.Itoa(n) != raw {
			return 0, fmt.Errorf("invalid native quota delegation %q", entry)
		}
		if name == radio {
			if found != 0 {
				return 0, errors.New("duplicate radio quota delegation")
			}
			found = uint16(n)
		}
	}
	if found == 0 {
		return 0, errors.New("radio has no delegated baseline in wmesh.global.qsdk_tdma_radios")
	}
	return found, nil
}

func quotaUCI(key string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pkg, _, _ := strings.Cut(key, ".")
	unchanged := func() error {
		delta, err := exec.CommandContext(ctx, "/sbin/uci", "-q", "changes", pkg).Output()
		if err != nil || len(strings.TrimSpace(string(delta))) != 0 {
			return fmt.Errorf("unavailable or uncommitted %s configuration", pkg)
		}
		return nil
	}
	if err := unchanged(); err != nil {
		return "", err
	}
	b, err := exec.CommandContext(ctx, "/sbin/uci", "-q", "get", key).Output()
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", key, err)
	}
	if err = unchanged(); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func quotaRead(radio string) (quotaState, error) {
	var s quotaState
	kind, err := quotaUCI("wireless." + radio)
	if err != nil {
		return s, err
	}
	if kind != "wifi-device" {
		return s, errors.New("UCI section is not a wireless radio")
	}
	policy, err := quotaUCI("wireless." + radio + ".tdma")
	if err != nil {
		return s, err
	}
	if s.Policy, err = quotaPolicy(policy); err != nil {
		return s, err
	}
	p := filepath.Join("/sys/class/net", radio)
	phy, err := os.Readlink(filepath.Join(p, "phy80211"))
	if err != nil {
		return s, err
	}
	id := []string{filepath.Base(phy)}
	for _, name := range []string{"/proc/sys/kernel/random/boot_id", filepath.Join(p, "ifindex"), filepath.Join(p, "address")} {
		b, e := os.ReadFile(name)
		if e != nil {
			return s, e
		}
		id = append(id, strings.TrimSpace(string(b)))
	}
	s.Identity = strings.Join(id, "/")
	snap, err := tdma.ReadRadio(tdma.DefaultRoot, radio)
	if err != nil {
		return s, err
	}
	cfg, err := os.ReadFile(filepath.Join(tdma.DefaultRoot, radio, "cfg"))
	if err != nil {
		return s, err
	}
	// The writer is defined only for the known six-argument ABI. Status
	// accepts extra driver fields, but rewriting an extended tuple cannot.
	rows := strings.Split(strings.TrimSpace(string(cfg)), "\n")
	if len(rows) != 6 {
		return s, errors.New("unknown native TDMA write ABI")
	}
	s.Live, err = tdma.ParseConfig(string(cfg))
	if err != nil || s.Live != snap.Config {
		return s, errors.New("unstable native configuration readback")
	}
	m := qsdkSpeedRange.FindStringSubmatch(string(cfg))
	if len(m) != 3 {
		return s, errors.New("native rate limits not advertised")
	}
	s.Min, _ = strconv.Atoi(m[1])
	s.Max, _ = strconv.Atoi(m[2])
	s.Empty = len(snap.Stats.Stations) == 0 && len(snap.Stats.Groups) == 0 && snap.Stats.GroupIDMap == 0
	return s, nil
}

type quotaOps struct {
	read  func() (quotaState, error)
	write func(tdma.Config) error
}

// Accept the native return code only in conjunction with an independent
// read. Some QSDK builds return EIO after successfully changing cfg.
func (o quotaOps) transition(from quotaState, to tdma.Config) (bool, error) {
	now, err := o.read()
	if err != nil {
		return false, err
	}
	if now != from || !now.Empty {
		return false, errors.New("radio identity, policy, allocation or configuration changed before write")
	}
	writeErr := o.write(to)
	got, err := o.read()
	if err != nil {
		return true, fmt.Errorf("cannot verify write: %w", err)
	}
	if got.Identity != from.Identity || got.Policy != from.Policy || got.Expected != from.Expected || !got.Empty || got.Live != to {
		return true, fmt.Errorf("native readback differs from proposed empty radio profile (setter error %v)", writeErr)
	}
	return true, nil
}

func runQSDKLimit(args []string) error {
	fs := flag.NewFlagSet("qsdk-limit", flag.ContinueOnError)
	radio := fs.String("radio", "", "QSDK radio device named in wireless UCI (wifiN)")
	apply := fs.Bool("apply", false, "reconcile an idle, explicitly delegated radio to its configured rate")
	restore := fs.Bool("restore", false, "restore this boot's saved original quota on an idle radio")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !qsdkRadio.MatchString(*radio) || fs.NArg() != 0 || (*apply && *restore) {
		return errors.New("supply -radio wifiN and at most one of -apply or -restore")
	}
	if !*restore {
		for _, p := range []string{filepath.Join(tdma.DefaultRoot, *radio, "cfg"), filepath.Join(tdma.DefaultRoot, *radio, "stats"), filepath.Join("/sys/class/net", *radio, "phy80211")} {
			if _, err := os.Lstat(p); os.IsNotExist(err) {
				fmt.Printf("radio=%s unavailable; native quota skipped\n", *radio)
				return nil
			} else if err != nil {
				return err
			}
		}
	}
	o := quotaOps{read: func() (quotaState, error) { return quotaRead(*radio) }, write: func(c tdma.Config) error {
		f, err := os.OpenFile(filepath.Join(tdma.DefaultRoot, *radio, "cfg"), os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = f.WriteString(quotaTuple(c) + "\n")
		closeErr := f.Close()
		return errors.Join(err, closeErr)
	}}
	if !*apply && !*restore {
		s, err := o.read()
		if err != nil {
			return err
		}
		t, err := quotaTarget(s)
		if err != nil {
			return err
		}
		fmt.Printf("radio=%s live=%d policy=%d driver_range=%d..%d target=%d empty=%t\n", *radio, s.Live.LimitMbps, s.Policy.LimitMbps, s.Min, s.Max, t.LimitMbps, s.Empty)
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("quota mutation requires root")
	}
	if *apply {
		o.read = func() (quotaState, error) {
			s, err := quotaRead(*radio)
			if err != nil {
				return s, err
			}
			entries, err := quotaUCI("wmesh.global.qsdk_tdma_radios")
			if err != nil {
				return s, err
			}
			s.Expected, err = quotaBaseline(entries, *radio)
			return s, err
		}
	}
	dir := filepath.Join("/var/run", "cameshd-qsdk-quota-"+*radio)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("unsafe radio quota state directory")
	}
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("concurrent quota operation: %w", err)
	}
	return quotaReconcile(o, filepath.Join(dir, "receipt.json"), *restore)
}

func quotaReconcile(o quotaOps, path string, restore bool) error {
	s, err := o.read()
	if err != nil {
		return err
	}
	var receipt quotaReceipt
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &receipt); err != nil {
			return err
		}
		a := receipt.Old
		a.LimitMbps = receipt.New.LimitMbps
		if a != receipt.New || receipt.Old.LimitMbps == 0 || receipt.Old.LimitMbps >= receipt.New.LimitMbps || int(receipt.Old.LimitMbps) < s.Min || int(receipt.New.LimitMbps) > s.Max {
			return errors.New("invalid native quota rollback receipt")
		}
		if receipt.Identity != s.Identity {
			return errors.New("quota receipt belongs to a different radio instance")
		}
		if s.Live != receipt.Old && s.Live != receipt.New {
			return errors.New("foreign live configuration; receipt preserved")
		}
		if restore {
			if _, err = quotaTarget(s); err != nil {
				return err
			}
			if s.Live != receipt.Old {
				if receipt.Old.LimitMbps > s.Policy.LimitMbps {
					return errors.New("saved limit exceeds current operator ceiling")
				}
				if _, err = o.transition(s, receipt.Old); err != nil {
					return err
				}
			}
			return os.Remove(path)
		}
		if s.Live == receipt.Old {
			if err = os.Remove(path); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if restore {
		return errors.New("no owned quota change to restore")
	}
	target, err := quotaTarget(s)
	if err != nil {
		return err
	}
	if target == s.Live {
		return nil
	}
	if !s.Empty {
		return errors.New("existing peer or group allocation; provision before association")
	}
	if len(data) > 0 && s.Live == receipt.New {
		return errors.New("restore or resolve the previous radio quota first")
	}
	if target.LimitMbps < s.Live.LimitMbps {
		return errors.New("live ceiling exceeds policy; administrator reconciliation required")
	}
	if s.Expected != s.Live.LimitMbps {
		return errors.New("live limit differs from the explicitly delegated baseline")
	}
	receipt = quotaReceipt{Identity: s.Identity, Old: s.Live, New: target}
	data, err = json.Marshal(receipt)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if attempted, applyErr := o.transition(s, target); applyErr != nil {
		if !attempted {
			return errors.Join(applyErr, os.Remove(path))
		}
		failure := applyErr
		// Retry the independent read after transient readback errors. Only
		// revert the exact owned target on the same idle radio instance.
		cur, e := o.read()
		if e != nil {
			return errors.Join(failure, e)
		}
		if cur.Identity == s.Identity && cur.Live == target && cur.Policy == s.Policy && cur.Empty {
			_, e = o.transition(cur, s.Live)
			if e != nil {
				return errors.Join(failure, e)
			}
			cur.Live = s.Live
		}
		if cur.Identity == s.Identity && cur.Live == s.Live {
			return errors.Join(failure, os.Remove(path))
		}
		return fmt.Errorf("%w; unresolved change, retaining receipt", failure)
	}
	fmt.Printf("quota verified: %d -> %d Mbit/s (before association)\n", s.Live.LimitMbps, target.LimitMbps)
	return nil
}
