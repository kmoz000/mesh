//go:build linux

package backhaul

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/iproute"
	"wantasticmesh/internal/nl80211"
)

// The provisioner supplies the receipt after creating or reserving the two
// isolated station members. This command never provisions, deletes or adopts
// a member of the running global supplicant.
type TrialNetdev struct {
	Name  string `json:"name"`
	Index int    `json:"ifindex"`
	MAC   string `json:"mac"`
}
type TrialMember struct {
	TrialNetdev
	PHY       int    `json:"phy"`
	Frequency int    `json:"frequency_mhz"`
	BSSID     string `json:"ap_bssid"`
}
type StationTrialReceipt struct {
	Boot           string        `json:"boot_id"`
	SAEFile        string        `json:"sae_file"`
	SSID           string        `json:"ssid"`
	Parent         TrialNetdev   `json:"mld"`
	Members        []TrialMember `json:"members"`
	Fallback       TrialMember   `json:"fallback"`
	FallbackSSID   string        `json:"fallback_ssid"`
	FallbackSource string        `json:"fallback_source"`
	FallbackPeer   string        `json:"fallback_peer"`
	EndpointCIDR   string        `json:"endpoint_ipv4_cidr,omitempty"`
}

var trialToken = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func trialMAC(s string) bool {
	mac, err := net.ParseMAC(s)
	return err == nil && len(mac) == 6 && mac.String() == s && mac[0]&1 == 0 && s != "00:00:00:00:00:00"
}

func (r StationTrialReceipt) validate() error {
	if len(r.FallbackSSID) < 1 || len(r.FallbackSSID) > 32 || r.FallbackSSID == r.SSID || len(r.Members) != 2 || r.Boot == "" || len(r.SSID) > 32 || !trialToken.MatchString(r.SSID) {
		return errors.New("requires two reserved MLO members and private SSID")
	}
	names, indices := map[string]bool{}, map[int]bool{}
	phys, peers := map[int]bool{}, map[string]bool{}
	for _, m := range append([]TrialMember{r.Fallback}, r.Members...) {
		if m.PHY < 0 || phys[m.PHY] || m.Frequency < 2400 || m.Frequency > 7125 || !trialMAC(m.BSSID) || peers[m.BSSID] {
			return errors.New("wrong or overlapping radio or peer identity")
		}
		phys[m.PHY], peers[m.BSSID] = true, true
	}
	for _, n := range []TrialNetdev{r.Parent, r.Fallback.TrialNetdev, r.Members[0].TrialNetdev, r.Members[1].TrialNetdev} {
		if !trialToken.MatchString(n.Name) || len(n.Name) > 15 || names[n.Name] || n.Index <= 0 || indices[n.Index] || !trialMAC(n.MAC) {
			return errors.New("invalid or duplicate netdev identity")
		}
		names[n.Name], indices[n.Index] = true, true
	}
	src, e1 := netip.ParseAddr(r.FallbackSource)
	dst, e2 := netip.ParseAddr(r.FallbackPeer)
	if e1 != nil || e2 != nil || !src.Is4() || !dst.Is4() || !src.IsGlobalUnicast() || !dst.IsGlobalUnicast() || src == dst {
		return errors.New("invalid fallback endpoints")
	}
	if r.EndpointCIDR != "" {
		p, e := netip.ParsePrefix(r.EndpointCIDR)
		if e != nil || !p.Addr().Is4() || !p.Addr().IsGlobalUnicast() || p.Contains(src) || p.Contains(dst) {
			return errors.New("invalid isolated endpoint")
		}
	}
	return nil
}
func trialRead(path string) string { v, _ := os.ReadFile(path); return strings.TrimSpace(string(v)) }
func trialCommand(ctx context.Context, name string, args ...string) (string, error) {
	sub, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b, e := exec.CommandContext(sub, name, args...).Output()
	return strings.TrimSpace(string(b)), e
}
func trialRequest(path, cmd string) (string, error) {
	c, e := hostapd.Open(path)
	if e != nil {
		return "", e
	}
	defer c.Close()
	s, e := c.Request(cmd, 350*time.Millisecond)
	return strings.TrimSpace(s), e
}

func (r StationTrialReceipt) checkRadios(radios []nl80211.Interface) error {
	for _, m := range append([]TrialMember{r.Fallback}, r.Members...) {
		found := false
		for _, v := range radios {
			if v.Wiphy != m.PHY {
				continue
			}
			if v.Name == m.Name {
				found = v.Ifindex == m.Index && v.Type == nl80211.InterfaceTypeStation && (!v.HaveFreq || v.FreqMHz == 0 || v.FreqMHz == uint32(m.Frequency))
				continue
			}
			if m.Name != r.Fallback.Name && (v.Type == nl80211.InterfaceTypeStation || v.Type == nl80211.InterfaceTypeAP && !v.HaveFreq || v.HaveFreq && v.FreqMHz != uint32(m.Frequency)) {
				return fmt.Errorf("radio phy%d is occupied by %s", m.PHY, v.Name)
			}
		}
		if !found {
			return fmt.Errorf("station %s did not match kernel receipt", m.Name)
		}
	}
	return nil
}

func (r StationTrialReceipt) check(ctx context.Context, vacant bool) error {
	if trialRead("/proc/sys/kernel/random/boot_id") != r.Boot {
		return errors.New("station trial receipt boot changed")
	}
	radios, e := nl80211.Interfaces()
	if e != nil {
		return e
	}
	if e = r.checkRadios(radios); e != nil {
		return e
	}
	// A third slave would share the MLD and invalidate its isolation.
	slaves, err := os.ReadDir(filepath.Join("/sys/class/net", r.Parent.Name))
	if err != nil {
		return err
	}
	needed := map[string]bool{r.Members[0].Name: true, r.Members[1].Name: true}
	for _, entry := range slaves {
		if name, ok := strings.CutPrefix(entry.Name(), "lower_"); ok {
			if !needed[name] {
				return errors.New("foreign slave on trial MLD")
			}
			delete(needed, name)
		}
	}
	if len(needed) != 0 {
		return errors.New("MLD kernel slave inventory incomplete")
	}
	registered, e := trialRequest(defaultGlobalCtrl, "INTERFACES")
	if e != nil {
		return e
	}
	reg := map[string]bool{}
	for _, line := range strings.Split(registered, "\n") {
		reg[strings.TrimSpace(line)] = true
	}
	if !reg[r.Fallback.Name] {
		return errors.New("global supplicant fallback missing")
	}
	for _, n := range []TrialNetdev{r.Parent, r.Members[0].TrialNetdev, r.Members[1].TrialNetdev, r.Fallback.TrialNetdev} {
		v, e := net.InterfaceByName(n.Name)
		if e != nil || v.Index != n.Index || v.HardwareAddr.String() != n.MAC {
			return fmt.Errorf("netdev %s changed", n.Name)
		}
		if n.Name == r.Fallback.Name {
			continue
		}
		if reg[n.Name] {
			return fmt.Errorf("%s already managed by global supplicant", n.Name)
		}
		master, e := os.Readlink(filepath.Join("/sys/class/net", n.Name, "master"))
		if n.Name == r.Parent.Name {
			if !errors.Is(e, os.ErrNotExist) {
				return errors.New("MLD already bridged")
			}
		} else if e != nil || filepath.Base(master) != r.Parent.Name {
			return fmt.Errorf("wrong MLD master on %s", n.Name)
		}
		addrs, e := v.Addrs()
		if e != nil {
			return e
		}
		endpoint := false
		for _, a := range addrs {
			p, e := netip.ParsePrefix(a.String())
			if e != nil {
				return e
			}
			if p.Addr().Is6() && p.Addr().IsLinkLocalUnicast() {
				continue
			}
			if n.Name == r.Parent.Name && a.String() == r.EndpointCIDR {
				endpoint = true
				continue
			}
			return fmt.Errorf("foreign address on %s", n.Name)
		}
		if n.Name == r.Parent.Name && endpoint != (r.EndpointCIDR != "") {
			return errors.New("isolated endpoint could not be verified")
		}
		if vacant && n.Name != r.Parent.Name {
			s, e := trialCommand(ctx, "iw", "dev", n.Name, "link")
			if e != nil || s != "Not connected." {
				return fmt.Errorf("%s not idle", n.Name)
			}
		}
		for _, af := range []string{"-4", "-6"} {
			routes, e := trialCommand(ctx, "ip", af, "route", "show", "table", "all", "dev", n.Name)
			if e != nil {
				return e
			}
			for _, v := range strings.Fields(routes) {
				if v == "default" || v == "::/0" || v == "0.0.0.0/0" {
					return fmt.Errorf("default route uses %s", n.Name)
				}
			}
		}
	}
	f := r.Fallback
	s, e := trialRequest(defaultGlobalCtrl, "IFNAME="+f.Name+" STATUS")
	if e != nil || statusField(s, "wpa_state") != "COMPLETED" || statusField(s, "bssid") != f.BSSID || statusField(s, "freq") != strconv.Itoa(f.Frequency) || statusField(s, "ssid") != r.FallbackSSID || statusField(s, "address") != f.MAC || statusField(s, "key_mgmt") != "SAE" {
		return errors.New("independent fallback association changed")
	}
	route, e := trialCommand(ctx, "ip", "-4", "route", "get", r.FallbackPeer, "from", r.FallbackSource)
	if e != nil || !iproute.MatchesLookup(route, f.Name, r.FallbackSource, r.FallbackPeer) {
		return errors.New("independent fallback route unverified")
	}
	_, e = trialCommand(ctx, "ping", "-I", r.FallbackSource, "-c", "1", "-W", "1", r.FallbackPeer)
	return e
}

func (r StationTrialReceipt) configs(dir, key string) (MLOConfig, []string, error) {
	k, e := hex.DecodeString(key)
	if e != nil || len(k) != 32 {
		return MLOConfig{}, nil, errors.New("requires private 64-hex SAE credential")
	}
	clear(k)
	c := MLOConfig{SSID: r.SSID, SAEPassword: key, MLDIfName: r.Parent.Name, CtrlDir: filepath.Join(dir, "ctrl")}
	for _, m := range r.Members {
		c.Links = append(c.Links, MLOLinkConfig{Phy: m.PHY, IfName: m.Name, FreqMHz: m.Frequency})
	}
	var out []string
	for i, l := range c.Links {
		conf := mloLinkConf(c, l, r.Parent.MAC)
		conf = strings.Replace(conf, "network={\n", fmt.Sprintf("freq_list=%d\nnetwork={\n\tbssid=%s\n", l.FreqMHz, r.Members[i].BSSID), 1)
		out = append(out, conf)
	}
	return c, out, nil
}
func (r StationTrialReceipt) secured(c MLOConfig, rows map[string]string) bool {
	st := mloState(c, rows)
	if !st.Complete(len(r.Members)) {
		return false
	}
	for _, m := range r.Members {
		s := rows[m.Name]
		if statusField(s, "bssid") != m.BSSID || statusField(s, "address") != m.MAC {
			return false
		}
		if st.Primary == m.Name && (statusField(s, "key_mgmt") != "SAE" || statusField(s, "pairwise_cipher") != "CCMP") {
			return false
		}
	}
	return true
}

// Pass both private configurations on unlinked file descriptors. Neither
// credential is ever exposed in argv or left at a pathname after launch.
func startPrivateSupplicant(ctx context.Context, program, dir string, cfg MLOConfig, configs []string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, program)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second
	for i, l := range cfg.Links {
		file, e := os.CreateTemp(dir, "net-")
		if e != nil {
			return nil, e
		}
		defer file.Close()
		if e = os.Remove(file.Name()); e != nil {
			return nil, e
		}
		if _, e = file.WriteString(configs[i]); e != nil {
			return nil, e
		}
		if _, e = file.Seek(0, 0); e != nil {
			return nil, e
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, file)
		if i != 0 {
			cmd.Args = append(cmd.Args, "-N")
		}
		cmd.Args = append(cmd.Args, "-Dnl80211", "-i", l.IfName, "-c", "/proc/self/fd/"+strconv.Itoa(3+i))
	}
	if e := cmd.Start(); e != nil {
		return nil, e
	}
	return cmd, nil
}

// CheckStationTrial verifies the retained identities, vacancy, channel/role
// separation and actual fallback traffic without starting a station.
func (r StationTrialReceipt) CheckStationTrial(ctx context.Context) error {
	if err := r.validate(); err != nil {
		return err
	}
	return r.check(ctx, true)
}

// RunStationTrial runs a dedicated foreground supplicant on received member
// identities. The timer and child lifetime are independent of the SSH client.
func RunStationTrial(ctx context.Context, r StationTrialReceipt, key, expectedSurvivor string, out io.Writer) (err error) {
	observer, err := newStationSurvivor(r, expectedSurvivor)
	if err != nil {
		return err
	}
	if err = r.CheckStationTrial(ctx); err != nil {
		return err
	}
	lock, err := os.Open(filepath.Join("/sys/class/net", r.Parent.Name))
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("/tmp", "camesh-msta-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cfg, configs, err := r.configs(dir, key)
	if err != nil {
		return err
	}
	if err = r.check(ctx, true); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Preserve the baseline for independent verification after the private
	// supplicant exits. No SETLINK is issued against retained devices.
	wasUp := map[int]bool{}
	for _, n := range []TrialNetdev{r.Parent, r.Members[0].TrialNetdev, r.Members[1].TrialNetdev} {
		v, e := net.InterfaceByIndex(n.Index)
		if e != nil || v.Name != n.Name || v.HardwareAddr.String() != n.MAC {
			return errors.New("station ownership changed before launch")
		}
		wasUp[n.Index] = v.Flags&net.FlagUp != 0
	}
	cmd, err := startPrivateSupplicant(ctx, "wpa_supplicant", dir, cfg, configs)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if e := r.check(check, true); e != nil {
			err = errors.Join(err, fmt.Errorf("post-trial station/fallback readback: %w", e))
		}
		for index, up := range wasUp {
			v, e := net.InterfaceByIndex(index)
			if e != nil || (v.Flags&net.FlagUp != 0) != up {
				err = errors.Join(err, fmt.Errorf("station provisioning guard must restore original admin state of ifindex %d", index))
			}
		}
	}()
	confirmed := false
	lastStates := map[string]string{}
	nextCheck := time.Now().Add(time.Second)
	for {
		rows := map[string]string{}
		for _, l := range cfg.Links {
			s, e := trialRequest(filepath.Join(cfg.CtrlDir+"-"+l.IfName, l.IfName), "STATUS")
			if e == nil {
				rows[l.IfName] = s
				state := statusField(s, "wpa_state")
				if trialToken.MatchString(state) && state != lastStates[l.IfName] {
					lastStates[l.IfName] = state
					fmt.Fprintf(out, "mlo_member=%s state=%s\n", l.IfName, state)
				}
			}
		}
		ready := r.secured(cfg, rows)

		if ready && !confirmed && ctx.Err() == nil {
			for _, l := range cfg.Links {
				socket := filepath.Join(cfg.CtrlDir+"-"+l.IfName, l.IfName)
				if value, e := trialRequest(socket, "GET_NETWORK 0 ieee80211w"); e != nil || value != "2" {
					return errors.New("private per-link PMF profile unconfirmed")
				}
			}
			confirmed = true
			fmt.Fprintf(out, "mlo_station=both_members_reported primary_security=SAE_CCMP required_pmf=2 parent=%s %s=%s@%d %s=%s@%d\n", r.Parent.Name, r.Members[0].Name, r.Members[0].BSSID, r.Members[0].Frequency, r.Members[1].Name, r.Members[1].BSSID, r.Members[1].Frequency)
		}
		if confirmed && ctx.Err() == nil {
			if err := observer.observe(r, cfg, rows, time.Now(), out); err != nil {
				return err
			}
		}
		if ctx.Err() == nil && time.Now().After(nextCheck) {
			if e := r.check(ctx, false); e != nil && ctx.Err() == nil {
				return e
			}
			nextCheck = time.Now().Add(time.Second)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return observer.finish(confirmed)
			}
			return fmt.Errorf("two-link station trial ended: %w", ctx.Err())
		case e := <-done:
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return observer.finish(confirmed)
			}
			return fmt.Errorf("private supplicant exited before trial completed: %v", e)
		case <-time.After(150 * time.Millisecond):
		}
	}
}
