package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
)

const leafStage = "/tmp/camesh-split-wds-ap"
const leafDir = leafStage + "/state/leaf"

// The stage is unique to this trial. Link publication refuses to overwrite an
// earlier identity or A/B receipt even if a coordinator accidentally retries.
func leafPublish(name, value string) error {
	f, e := os.CreateTemp(leafDir, "publish.")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = fmt.Fprintln(f, value)
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Link(f.Name(), leafDir+"/"+name)
}

func leafTick(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(125 * time.Millisecond):
		for _, f := range []string{leafStage + "/stop", leafStage + "/state/closing", leafDir + "/stop"} {
			if _, err := os.Lstat(f); !os.IsNotExist(err) {
				return errors.New("leaf lease closed")
			}
		}
		return nil
	}
}

func holdLeaf() error {
	if len(os.Args) != 3 || filepath.Dir(os.Args[0]) != leafStage {
		return errors.New("leaf holder requires the private AP stage and a supervisor")
	}
	parent, e := strconv.Atoi(os.Args[2])
	if e != nil || parent <= 1 {
		return errors.New("invalid parent")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 1, uintptr(syscall.SIGKILL), 0, 0, 0, 0); errno != 0 {
		return errno
	}
	if os.Getppid() != parent {
		return errors.New("leaf supervisor changed")
	}
	grant, e := privateValue(leafDir + "/grant")
	if e != nil {
		return e
	}
	f := strings.Fields(grant)
	if len(f) != 6 {
		return errors.New("incomplete leaf grant")
	}
	phy, e1 := strconv.Atoi(f[0])
	due, e2 := strconv.Atoi(f[1])
	now, e3 := uptime()
	if e1 != nil || e2 != nil || e3 != nil || phy < 0 || due-now < 3 || due-now > 40 {
		return errors.New("invalid leaf grant")
	}
	a, btarget, bridgeMAC, endpointMAC := f[2], f[3], f[4], f[5]
	unique := make(map[string]bool)
	for _, addr := range []string{a, btarget, bridgeMAC, endpointMAC} {
		m, e := net.ParseMAC(addr)
		if e != nil || len(m) != 6 || m.String() != addr || m[0]&1 != 0 || addr == "00:00:00:00:00:00" || unique[addr] {
			return errors.New("invalid or reused leaf address")
		}
		unique[addr] = true
	}
	const bridge = "br-l24w"
	key, e := privateValue(leafStage + "/sae")
	k, err := hex.DecodeString(key)
	if e != nil || err != nil || len(k) != 32 {
		return errors.New("invalid private SAE")
	}
	base, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer stop()
	ctx, cancel := context.WithTimeout(base, time.Duration(due-now)*time.Second)
	defer cancel()
	c, e := nl80211.Open()
	if e != nil {
		return e
	}
	defer c.Close()
	existing, e := net.Interfaces()
	if e != nil {
		return e
	}
	for _, it := range existing {
		if it.Name == "cawds26" || it.Name == "ca-l-port" {
			return errors.New("leaf device already exists")
		}
		unique[it.HardwareAddr.String()] = true
	}
	for {
		if err := leafTick(ctx); err != nil {
			return err
		}
		permit, err := privateValue(leafDir + "/armed")
		if err == nil && permit == strconv.Itoa(os.Getpid()) {
			break
		}
		if !os.IsNotExist(err) {
			return errors.New("invalid independent leaf watchdog")
		}
	}
	if _, err := run(ctx, "ip", "link", "add", "name", bridge, "address", bridgeMAC, "type", "bridge"); err != nil {
		return err
	}
	br, e := net.InterfaceByName(bridge)
	if e != nil || br.HardwareAddr.String() != bridgeMAC {
		return errors.New("leaf bridge changed at creation")
	}
	if e := leafPublish("bridge-index", strconv.Itoa(br.Index)); e != nil {
		return e
	}
	if _, e := run(ctx, "ip", "link", "set", bridge, "up"); e != nil {
		return e
	}
	it, mac, e := c.NewOwnedFourAddrStation(phy, "cawds26")
	if e != nil {
		return fmt.Errorf("create private leaf: %w", e)
	}
	r := receipt{it, net.HardwareAddr(mac[:])}
	if mac == [6]byte{} || mac[0]&1 != 0 || unique[r.mac.String()] {
		return errors.New("non-unique station MAC")
	}
	if e := prepare(c, r); e != nil {
		return e
	}
	leaf := band{r: r, bridge: bridge, subnet: "198.18.56.", bssid: a, freq: "5745", ctrl: leafDir + "/wpa", endpointMAC: endpointMAC, bridgeMAC: bridgeMAC}
	ep, e := startEndpoint(ctx, &leaf, 2)
	if e != nil {
		return e
	}
	defer stopChild(ep)
	if e := os.Mkdir(leaf.ctrl, 0700); e != nil {
		return e
	}
	values := r.mac.String() + " " + endpointMAC
	if e := leafPublish("identity", values); e != nil {
		return e
	}
	waitGrant := func(name string) error {
		for {
			if e := leafTick(ctx); e != nil {
				return e
			}
			v, e := privateValue(leafDir + "/" + name)
			if e == nil && v == values {
				return nil
			}
			if !errors.Is(e, os.ErrNotExist) {
				return errors.New("invalid leaf transition grant")
			}
			if name == "move" {
				if e := secureStation(ctx, c, leaf); e != nil {
					return e
				}
			}
		}
	}
	if e := waitGrant("join"); e != nil {
		return e
	}
	requirePolicy := func() error { return leafRadioPolicy(ctx, c, r) }
	if e := requirePolicy(); e != nil {
		return e
	}
	cmd, profile, e := stationSupplicant(ctx, c, &leaf, key, requirePolicy)
	if e != nil {
		return e
	}
	defer os.Remove(profile)
	defer stopChild(cmd)
	for _, phase := range []string{"a", "b"} {
		if phase == "b" {
			if e := waitGrant("move"); e != nil {
				return e
			}
			record, err := recordingEnabled()
			if err != nil {
				return err
			}
			if record {
				if err := leafPublish("probe-request", "1"); err != nil {
					return err
				}
				for {
					if err := leafTick(ctx); err != nil {
						return err
					}
					if _, err := privateValue(leafDir + "/probe-armed"); err == nil {
						break
					} else if !os.IsNotExist(err) {
						return err
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
				}
			}
			if err := requirePolicy(); err != nil {
				return err
			}
			m, err := os.Readlink("/sys/class/net/cawds26/master")
			currentBridge, berr := net.InterfaceByName(bridge)
			if err != nil || berr != nil || filepath.Base(m) != bridge || currentBridge.Index != br.Index || currentBridge.HardwareAddr.String() != bridgeMAC {
				return errors.New("leaf bridge changed before reassociation")
			}
			if record {
				if err := markHandoff("handoff-move"); err != nil {
					return err
				}
			}
			if _, e := run(ctx, "ip", "link", "set", "cawds26", "nomaster"); e != nil {
				return e
			}
			ctl, e := hostapd.Open(leaf.ctrl + "/cawds26")
			if e != nil {
				return e
			}
			for _, op := range []string{"DISCONNECT", "SET_NETWORK 0 bssid " + btarget, "SELECT_NETWORK 0"} {
				value, err := ctl.Request(op, time.Second)
				if err != nil || strings.TrimSpace(value) != "OK" {
					ctl.Close()
					return fmt.Errorf("private supplicant refused %s", strings.Fields(op)[0])
				}
			}
			ctl.Close()
			leaf.bssid = btarget
		}
		for {
			if e := leafTick(ctx); e != nil {
				return e
			}
			if secureStation(ctx, c, leaf) == nil {
				break
			}
		}
		currentBridge, be := net.InterfaceByName(bridge)
		if be != nil || currentBridge.Index != br.Index || currentBridge.HardwareAddr.String() != bridgeMAC {
			return errors.New("leaf bridge changed before attach")
		}
		if _, e := run(ctx, "ip", "link", "set", "cawds26", "master", bridge); e != nil {
			return e
		}
		m, e := os.Readlink("/sys/class/net/cawds26/master")
		if e != nil || filepath.Base(m) != bridge {
			return errors.New("leaf master changed")
		}
		route, e := run(ctx, "nsenter", "-t", leaf.nsPID, "-n", "ip", "-4", "route", "get", "198.18.56.1", "from", "198.18.56.2")
		if e != nil || !strings.Contains(" "+route+" ", " dev ca-behind ") {
			return errors.New("leaf route changed")
		}
		out, e := run(ctx, "nsenter", "-t", leaf.nsPID, "-n", "ping", "-I", "198.18.56.2", "-c", "2", "-W", "1", "198.18.56.1")
		if e != nil || !(strings.Contains(out, "2 packets transmitted, 2 received") || strings.Contains(out, "2 packets transmitted, 2 packets received")) {
			return fmt.Errorf("leaf %s packet test failed: %s", phase, out)
		}
		if e := secureStation(ctx, c, leaf); e != nil {
			return e
		}
		fmt.Printf("phase=%s bssid=%s station=%s forwarded=%s source=198.18.56.2 destination=198.18.56.1 replies=2/2\n", phase, leaf.bssid, r.mac, endpointMAC)
		if phase == "b" {
			if _, err := os.Stat(leafDir + "/handoff-move"); err == nil {
				if err := markHandoff("handoff-b"); err != nil {
					return err
				}
			}
		}
		if e := leafPublish(phase+"-service", values); e != nil {
			return e
		}
	}
	for {
		if e := leafTick(ctx); e != nil {
			return e
		}
		if err := secureStation(ctx, c, leaf); err != nil {
			return err
		}
	}
}

// Open a pidfd before comparing the executable, kernel start time and arguments.
// A recycled numeric PID can never receive this watchdog signal.
func stopLeafProcess() error {
	if len(os.Args) != 4 || filepath.Dir(os.Args[0]) != leafStage {
		return errors.New("invalid leaf stop")
	}
	pid, e := strconv.Atoi(os.Args[2])
	if e != nil || pid <= 1 {
		return errors.New("invalid leaf pid")
	}
	p, e := os.FindProcess(pid)
	if e != nil {
		return e
	}
	defer p.Release()
	h, ok := any(p).(interface{ WithHandle(func(uintptr)) error })
	if !ok || h.WithHandle(func(uintptr) {}) != nil {
		return errors.New("leaf cleanup requires pidfd")
	}
	base := fmt.Sprintf("/proc/%d", pid)
	actual, e := os.Stat(base + "/exe")
	if e != nil {
		return e
	}
	expected, e := os.Stat(leafStage + "/leaf-hold")
	if e != nil || !os.SameFile(expected, actual) {
		return errors.New("leaf executable changed")
	}
	stat, e := os.ReadFile(base + "/stat")
	if e != nil {
		return e
	}
	i := strings.LastIndexByte(string(stat), ')')
	if i < 0 {
		return errors.New("invalid proc stat")
	}
	f := strings.Fields(string(stat)[i+1:])
	if len(f) < 20 || f[19] != os.Args[3] {
		return errors.New("leaf process changed")
	}
	args, e := os.ReadFile(base + "/cmdline")
	if e != nil {
		return e
	}
	argv := strings.Split(string(args), "\x00")
	if len(argv) != 4 || argv[0] != leafStage+"/leaf-hold" || argv[1] != "leaf" {
		return errors.New("wrong leaf role")
	}
	return p.Kill()
}
