package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
)

const joinStage = "/tmp/camesh-split-wds-join"

type band struct {
	r                                            receipt
	bridge, subnet, bssid, freq, ctrl, bridgeMAC string
	endpointMAC, nsPID                           string
}

func privateValue(path string) (string, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return "", e
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 512 {
		return "", errors.New("unsafe private input " + path)
	}
	raw, e := os.ReadFile(path)
	return strings.TrimSpace(string(raw)), e
}
func atomicValue(name, value string) error {
	tmp, e := os.CreateTemp(joinStage+"/run", "publish.")
	if e != nil {
		return e
	}
	path := tmp.Name()
	defer os.Remove(path)
	_, e = tmp.WriteString(value + "\n")
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(path, joinStage+"/"+name)
}

func uptime() (int, error) {
	b, e := os.ReadFile("/proc/uptime")
	if e != nil {
		return 0, e
	}
	s := strings.Fields(string(b))
	if len(s) == 0 {
		return 0, errors.New("empty uptime")
	}
	n, _, _ := strings.Cut(s[0], ".")
	return strconv.Atoi(n)
}
func waitForJoin(ctx context.Context, c *nl80211.Client, owned []receipt) error {
	if filepath.Dir(os.Args[0]) != joinStage || len(owned) != 2 {
		return errors.New("wrong association stage")
	}
	if err := atomicValue("pair-ready", "ready"); err != nil {
		return err
	}
	maximumGrant := 32
	overall := 65 * time.Second
	if mode, err := privateValue(joinStage + "/front-service"); err == nil && mode == "1" {
		maximumGrant = 82
		overall = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, overall)
	defer cancel()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if _, e := os.Lstat(joinStage + "/stop"); !os.IsNotExist(e) {
			return errors.New("stop requested")
		}
		grant, e := privateValue(joinStage + "/join")
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		f := strings.Fields(grant)
		if len(f) != 3 {
			return errors.New("invalid association grant")
		}
		deadline, e := strconv.Atoi(f[2])
		now, ne := uptime()
		if e != nil || ne != nil || deadline-now < 4 || deadline-now > maximumGrant {
			return errors.New("grant expired or out of bounds")
		}
		sub, end := context.WithTimeout(ctx, time.Duration(deadline-now)*time.Second)
		defer end()
		return joinPair(sub, c, owned, f[:2])
	}
}
func run(ctx context.Context, cmd string, args ...string) (string, error) {
	child, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, e := exec.CommandContext(child, cmd, args...).CombinedOutput()
	return strings.TrimSpace(string(raw)), e
}
func stopChild(cmd *exec.Cmd) {
	cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		cmd.Process.Kill()
		<-done
	}
}

// Each behind-station source lives in its own throwaway namespace, so both
// directions use an actual forwarded MAC and the host firewall is untouched.
// Terminating the namespace owner releases both ends of its veth pair.
func startEndpoint(ctx context.Context, b *band, slot int) (*exec.Cmd, error) {
	lifetime := "65"
	if mode, err := privateValue(joinStage + "/front-service"); err == nil && mode == "1" {
		lifetime = "105"
	}
	ns := exec.Command("/bin/sleep", lifetime)
	if slot == 2 {
		enabled, err := recordingEnabled()
		if err != nil {
			return nil, err
		}
		if enabled {
			ns = exec.Command(leafStage+"/leaf-hold", "record-endpoint", strconv.Itoa(os.Getpid()))
			ns.Stderr = os.Stderr
		}
	}
	ns.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET, Pdeathsig: syscall.SIGKILL}
	if err := ns.Start(); err != nil {
		return nil, err
	}
	b.nsPID = strconv.Itoa(ns.Process.Pid)
	leaf := "ca-behind"
	port := "cawdsva"
	switch slot {
	case 1:
		port = "cawdsvb"
	case 2:
		port = "ca-l-port"
	}
	inNS := func(args ...string) error {
		out, e := run(ctx, "nsenter", append([]string{"-t", b.nsPID, "-n", "ip"}, args...)...)
		if e != nil {
			return fmt.Errorf("endpoint setup: %s: %w", out, e)
		}
		return nil
	}
	for _, args := range [][]string{
		{"link", "add", "name", leaf, "address", b.endpointMAC, "type", "veth", "peer", "name", port},
		{"link", "set", port, "netns", strconv.Itoa(os.Getpid())},
		{"link", "set", leaf, "up"},
		{"addr", "add", b.subnet + "2/30", "dev", leaf},
	} {
		if e := inNS(args...); e != nil {
			stopChild(ns)
			return nil, e
		}
	}
	for _, args := range [][]string{{"link", "set", port, "master", b.bridge}, {"link", "set", port, "up"}} {
		if out, e := run(ctx, "ip", args...); e != nil {
			stopChild(ns)
			return nil, fmt.Errorf("bridge endpoint: %s: %w", out, e)
		}
	}
	return ns, nil
}

func secureStation(ctx context.Context, c *nl80211.Client, b band) error {
	it, e := readback(c, b.r, false)
	if e != nil {
		return e
	}
	if !it.FourAddr {
		return errors.New("lost four-address mode")
	}
	conn, e := hostapd.Open(b.ctrl + "/" + b.r.iface.Name)
	if e != nil {
		return e
	}
	defer conn.Close()
	st, e := conn.Request("STATUS", 250*time.Millisecond)
	if e != nil {
		return e
	}
	fields := map[string]string{}
	for _, line := range strings.Split(st, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			fields[k] = v
		}
	}
	for k, v := range map[string]string{"wpa_state": "COMPLETED", "freq": b.freq, "bssid": b.bssid, "ssid": "ca-split-wds", "key_mgmt": "SAE", "address": b.r.mac.String(), "id": "0"} {
		if fields[k] != v {
			return fmt.Errorf("%s %s=%s", it.Name, k, fields[k])
		}
	}
	for k, v := range map[string]string{"ieee80211w": "2", "multi_ap_backhaul_sta": "1", "pairwise": "CCMP"} {
		got, e := conn.Request("GET_NETWORK 0 "+k, 250*time.Millisecond)
		if e != nil || got != v {
			return fmt.Errorf("%s cannot verify %s", it.Name, k)
		}
	}
	dump, e := run(ctx, "iw", "dev", it.Name, "link")
	if e != nil || !strings.HasPrefix(dump, "Connected to "+b.bssid+" (on "+it.Name+")") {
		return errors.New("independent association mismatch on " + it.Name)
	}
	return nil
}
func stationSupplicant(ctx context.Context, c *nl80211.Client, b *band, key string, beforeScan func() error) (*exec.Cmd, string, error) {
	if e := verifyIdle(b.r); e != nil {
		return nil, "", e
	}
	it, e := readback(c, b.r, true)
	if e != nil {
		return nil, "", e
	}
	if !it.FourAddr {
		return nil, "", errors.New("station not in four-address mode")
	}
	if e := ctx.Err(); e != nil {
		return nil, "", e
	}
	if e := nl80211.SetInterfaceUp(it.Name); e != nil {
		return nil, "", e
	}
	it, e = readback(c, b.r, false)
	if e != nil {
		return nil, "", e
	}
	if !it.FourAddr {
		return nil, "", fmt.Errorf("%s: four-address mode lost on link up", it.Name)
	}
	link, e := run(ctx, "iw", "dev", it.Name, "link")
	if e != nil || strings.TrimSpace(link) != "Not connected." {
		return nil, "", fmt.Errorf("%s: cannot verify unassociated station after link up", it.Name)
	}
	phyPath, e := filepath.EvalSymlinks("/sys/class/ieee80211/phy" + strconv.Itoa(it.Wiphy) + "/device/driver")
	if e != nil || filepath.Base(phyPath) != "mac80211_hwsim" {
		if e := backhaul.ConfigureQSDKMultiAPStation(it.Name); e != nil {
			return nil, "", e
		}
		fmt.Printf("qsdk_multi_ap_verified station=%s wds=1 map=1 map_bss_type=128\n", it.Name)
	}
	conf := "ctrl_interface=" + b.ctrl + "\nupdate_config=0\nsae_pwe=1\npmf=2\nnetwork={\n ssid=\"ca-split-wds\"\n bssid=" + b.bssid + "\n scan_freq=" + b.freq + "\n freq_list=" + b.freq + "\n key_mgmt=SAE\n ieee80211w=2\n pairwise=CCMP\n group=CCMP\n proto=RSN\n multi_ap_backhaul_sta=1\n sae_password=\"" + key + "\"\n}\n"
	path := b.ctrl + "/profile"
	if e := os.WriteFile(path, []byte(conf), 0600); e != nil {
		return nil, "", e
	}
	if beforeScan != nil {
		if err := beforeScan(); err != nil {
			os.Remove(path)
			return nil, "", err
		}
	}
	cmd := exec.Command("wpa_supplicant", "-Dnl80211", "-i", it.Name, "-c", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if e := cmd.Start(); e != nil {
		os.Remove(path)
		return nil, "", e
	}
	return cmd, path, nil
}

func joinPair(ctx context.Context, c *nl80211.Client, owned []receipt, targets []string) error {
	key, e := privateValue(joinStage + "/sae")
	raw, de := hex.DecodeString(key)
	if e != nil || de != nil || len(raw) != 32 {
		return errors.New("invalid private SAE material")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, e := os.Lstat(joinStage + "/stop"); !os.IsNotExist(e) {
					cancel()
					return
				}
			}
		}
	}()
	// Bind the two supplicants' parent-death signals to this live Go thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	bands := []band{{r: owned[0], bridge: "br-a24w", subnet: "198.18.54.", freq: "2417"}, {r: owned[1], bridge: "br-b24w", subnet: "198.18.55.", freq: "5745"}}
	used := map[string]bool{}
	for _, r := range owned {
		used[r.mac.String()] = true
	}
	for i := range bands {
		b := &bands[i]
		b.bssid = targets[i]
		m, e := net.ParseMAC(b.bssid)
		if e != nil || len(m) != 6 || m.String() != b.bssid || m[0]&1 != 0 || m.String() == "00:00:00:00:00:00" || used[b.bssid] {
			return errors.New("invalid or colliding AP BSSID")
		}
		used[b.bssid] = true
		b.bridgeMAC, e = privateValue(joinStage + "/run/" + b.bridge + ".mac")
		if e != nil || used[b.bridgeMAC] {
			return errors.New("bridge identity unavailable or in use")
		}
		used[b.bridgeMAC] = true
		source, e := net.ParseMAC(b.bridgeMAC)
		if e != nil || len(source) != 6 {
			return errors.New("invalid bridge MAC")
		}
		source[0] ^= 0x08
		b.endpointMAC = source.String()
		if used[b.endpointMAC] {
			return errors.New("endpoint MAC collision")
		}
		used[b.endpointMAC] = true
		dev, e := net.InterfaceByName(b.bridge)
		expectedIdx, ie := privateValue(joinStage + "/run/" + b.bridge + ".index")
		if e != nil || ie != nil || strconv.Itoa(dev.Index) != expectedIdx || dev.HardwareAddr.String() != b.bridgeMAC {
			return errors.New("bridge changed before station setup")
		}
	}
	for i := range bands {
		b := &bands[i]
		endpoint, e := startEndpoint(ctx, b, i)
		if e != nil {
			return e
		}
		defer stopChild(endpoint)
		b.ctrl = joinStage + "/run/" + b.r.iface.Name
		if e := os.Mkdir(b.ctrl, 0700); e != nil {
			return e
		}
		cmd, profile, e := stationSupplicant(ctx, c, b, key, nil)
		if e != nil {
			return e
		}
		defer os.Remove(profile)
		defer stopChild(cmd)
	}
	for _, b := range bands {
		for {
			if e := secureStation(ctx, c, b); e == nil {
				break
			} else if ctx.Err() != nil {
				return fmt.Errorf("association deadline: %w", e)
			}
			time.Sleep(150 * time.Millisecond)
		}
		if _, e := run(ctx, "ip", "link", "set", "dev", b.r.iface.Name, "master", b.bridge); e != nil {
			return e
		}
	}
	values := fmt.Sprintf("%s %s %s %s", bands[0].r.mac, bands[0].endpointMAC, bands[1].r.mac, bands[1].endpointMAC)
	for _, b := range bands {
		if e := secureStation(ctx, c, b); e != nil {
			return e
		}
		m, e := os.Readlink("/sys/class/net/" + b.r.iface.Name + "/master")
		if e != nil || filepath.Base(m) != b.bridge {
			return errors.New("station bridge differs")
		}
		route, e := run(ctx, "nsenter", "-t", b.nsPID, "-n", "ip", "-4", "route", "get", b.subnet+"1", "from", b.subnet+"2")
		if e != nil || !strings.Contains(" "+route+" ", " dev ca-behind ") {
			return errors.New("independent route failed")
		}
		out, e := run(ctx, "nsenter", "-t", b.nsPID, "-n", "ping", "-I", b.subnet+"2", "-c", "2", "-i", "1", "-W", "1", b.subnet+"1")
		if e != nil || !(strings.Contains(out, "2 packets transmitted, 2 received, 0% packet loss") || strings.Contains(out, "2 packets transmitted, 2 packets received, 0% packet loss")) {
			return fmt.Errorf("source-bound ping %s: %s", b.bridge, out)
		}
		fmt.Printf("protected_association peer=%s station=%s bridge=%s bridge_mac=%s forwarded_source=%s service=%s->%s\n", b.bssid, b.r.mac, b.bridge, b.bridgeMAC, b.endpointMAC, b.subnet+"2", b.subnet+"1")
	}
	if e := atomicValue("local-service", values); e != nil {
		return e
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(600 * time.Millisecond):
			for _, b := range bands {
				if e := secureStation(ctx, c, b); e != nil {
					return e
				}
			}
		}
	}
}
