//go:build linux

package mloap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/iproute"
)

// RecoverySpec is a creation-time receipt for a disposable, dedicated MLD.
// A matching name discovered at runtime never constitutes ownership.
type RecoverySpec struct {
	ControlBackend    string           `json:"control_backend,omitempty"`
	Scope             string           `json:"scope"`
	BootID            string           `json:"boot_id"`
	MLD               string           `json:"mld"`
	IfIndex           int              `json:"ifindex"`
	Phy               int              `json:"phy"`
	MAC               string           `json:"mac"`
	LeafMAC           string           `json:"leaf_mac"`
	HostapdPID        int              `json:"hostapd_pid"`
	HostapdStartTicks uint64           `json:"hostapd_start_ticks"`
	HostapdGlobal     string           `json:"hostapd_global"`
	Links             [2]RecoveryLink  `json:"links"`
	Fallback          RecoveryFallback `json:"fallback"`
}

type RecoveryLink struct {
	ID        int    `json:"id"`
	Control   string `json:"control"`
	Config    string `json:"config"`
	Address   string `json:"address"`
	Frequency int    `json:"frequency_mhz"`
}

type RecoveryFallback struct {
	Interface string `json:"interface"`
	IfIndex   int    `json:"ifindex"`
	Phy       int    `json:"phy"`
	MAC       string `json:"mac"`
	PeerMAC   string `json:"peer_mac"`
	Bridge    string `json:"bridge"`
	Frequency int    `json:"frequency_mhz"`
	Source    string `json:"source"`
	Target    string `json:"target"`
}

// ReadRecoverySpec accepts only a private, strict, root-owned receipt. The
// operator must create it alongside the hostapd instance at provisioning.
func ReadRecoverySpec(path string) (RecoverySpec, error) {
	var s RecoverySpec
	if !filepath.IsAbs(path) || os.Geteuid() != 0 {
		return s, ErrLinuxOwnership
	}
	b, err := privateRootFile(path, 8192)
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&s); err != nil {
		return s, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return s, ErrLinuxOwnership
	}
	if s.ControlBackend != "" && s.ControlBackend != "grouped" && s.ControlBackend != "per_member" {
		return s, fmt.Errorf("unknown AP recovery control backend %q", s.ControlBackend)
	}
	if s.Scope != "cameshd_private_mesh_mld" || s.MLD == "" || !validRecoveryMAC(s.MAC) || !validRecoveryMAC(s.LeafMAC) || s.IfIndex <= 0 || s.Phy < 0 || s.HostapdPID <= 1 || s.HostapdStartTicks == 0 || !filepath.IsAbs(s.HostapdGlobal) {
		return s, ErrLinuxOwnership
	}
	if s.Links[0].ID < 0 || s.Links[0].ID > 15 || s.Links[1].ID < 0 || s.Links[1].ID > 15 || s.Links[0].ID == s.Links[1].ID || s.Links[0].Address == s.Links[1].Address {
		return s, ErrLinuxOwnership
	}
	for _, l := range s.Links {
		if l.Frequency <= 0 || !filepath.IsAbs(l.Control) || !filepath.IsAbs(l.Config) || !validRecoveryMAC(l.Address) || filepath.Dir(filepath.Dir(l.Control)) != filepath.Dir(s.HostapdGlobal) || filepath.Dir(l.Config) != filepath.Dir(s.HostapdGlobal) {
			return s, ErrLinuxOwnership
		}
	}
	source, e1 := netip.ParseAddr(s.Fallback.Source)
	target, e2 := netip.ParseAddr(s.Fallback.Target)
	if s.Fallback.Interface == "" || e1 != nil || e2 != nil || !source.Is4() || !target.Is4() || !source.IsGlobalUnicast() || !target.IsGlobalUnicast() || source == target || s.Fallback.Interface == s.MLD || s.Fallback.IfIndex <= 0 || s.Fallback.Phy < 0 || s.Fallback.Phy == s.Phy || !validRecoveryMAC(s.Fallback.MAC) || !validRecoveryMAC(s.Fallback.PeerMAC) || s.Fallback.Bridge == "" || s.Fallback.Frequency <= 0 {
		return s, ErrLinuxOwnership
	}
	for _, name := range []string{s.MLD, s.Fallback.Interface, s.Fallback.Bridge} {
		if name != "" && !validRecoveryName(name) {
			return s, ErrLinuxOwnership
		}
	}
	parent := filepath.Dir(path)
	st, err := os.Lstat(parent)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != 0 || parent != filepath.Dir(s.HostapdGlobal) {
		return s, ErrLinuxOwnership
	}
	return s, nil
}

func validRecoveryName(s string) bool {
	if len(s) > 15 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func validRecoveryMAC(s string) bool {
	b, err := net.ParseMAC(s)
	if err != nil || len(b) != 6 || b[0]&1 != 0 {
		return false
	}
	for _, v := range b {
		if v != 0 {
			return true
		}
	}
	return false
}

func exactLines(raw []byte) map[string]string {
	m := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		p := strings.SplitN(line, "=", 2)
		if len(p) == 2 {
			if _, exists := m[p[0]]; exists {
				m[p[0]] = ""
			} else {
				m[p[0]] = p[1]
			}
		}
	}
	return m
}

func exactIWInfo(raw []byte, ifindex, phy int, mac, kind string) bool {
	want := map[string]string{"ifindex": strconv.Itoa(ifindex), "wiphy": strconv.Itoa(phy), "addr": strings.ToLower(mac), "type": kind}
	found := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			if _, ok := want[fields[0]]; ok {
				found[fields[0]] = fields[1]
			}
		}
	}
	for key, value := range want {
		if found[key] != value {
			return false
		}
	}
	return true
}

type LinuxRecovery struct {
	Spec     RecoverySpec
	SpecPath string
	GuardDir string
}

func (r *LinuxRecovery) localCmd(bin string, args ...string) ([]byte, error) {
	c := exec.Command(bin, args...)
	return c.CombinedOutput()
}

func (r *LinuxRecovery) VerifyOwner() error {
	s := r.Spec
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || strings.TrimSpace(string(b)) != s.BootID {
		return ErrLinuxOwnership
	}
	ticks, err := processStartTicks(s.HostapdPID)
	if err != nil || ticks != s.HostapdStartTicks {
		return ErrLinuxOwnership
	}
	cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", s.HostapdPID))
	if err != nil || !bytes.Contains(cmd, []byte(s.HostapdGlobal)) || !bytes.Contains(cmd, []byte("hostapd")) {
		return ErrLinuxOwnership
	}
	if err := privateRootSocket(s.HostapdGlobal); err != nil {
		return err
	}
	for _, l := range s.Links {
		if err := privateRootSocket(l.Control); err != nil {
			return err
		}
		config, err := privateRootFile(l.Config, 8192)
		if err != nil {
			return err
		}
		lines := strings.Split(string(config), "\n")
		foundBSSID, foundMLD, foundIface := false, false, false
		for _, line := range lines {
			switch line {
			case "bssid=" + strings.ToLower(l.Address):
				foundBSSID = true
			case "mld_ap=1":
				foundMLD = true
			case "interface=" + s.MLD:
				foundIface = true
			}
		}
		if !foundBSSID || !foundMLD || !foundIface {
			return ErrLinuxOwnership
		}
	}
	info, err := r.localCmd("iw", "dev", s.MLD, "info")
	if err != nil {
		return ErrLinuxOwnership
	}
	if !exactIWInfo(info, s.IfIndex, s.Phy, s.MAC, "AP") {
		return ErrLinuxOwnership
	}
	linkLines := 0
	lines := strings.Split(string(info), "\n")
	for j, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 7 || fields[0] != "-" || fields[1] != "link" || fields[2] != "ID" || fields[4] != "link" || fields[5] != "addr" {
			continue
		}
		linkLines++
		match := false
		for _, l := range s.Links {
			if fields[3] == strconv.Itoa(l.ID) && strings.EqualFold(fields[6], l.Address) && j+1 < len(lines) && strings.Contains(lines[j+1], fmt.Sprintf("(%d MHz)", l.Frequency)) {
				match = true
			}
		}
		if !match {
			return ErrLinuxOwnership
		}
	}
	if linkLines > 2 {
		return ErrLinuxOwnership
	}
	if linkLines == 0 {
		for i, l := range s.Links {
			raw, err := r.ctrl(i, "STATUS")
			if err != nil {
				return err
			}
			fields := exactLines([]byte(raw))
			if fields["state"] != "DISABLED" || fields["num_links"] != "0" || fields["link_id"] != strconv.Itoa(l.ID) || !strings.EqualFold(fields["link_addr"], l.Address) || fields["freq"] != strconv.Itoa(l.Frequency) {
				return ErrLinuxOwnership
			}
		}
	}
	return nil
}

func (r *LinuxRecovery) ctrl(i int, command string) (string, error) {
	c, err := hostapd.Open(r.Spec.Links[i].Control)
	if err != nil {
		return "", err
	}
	defer c.Close()
	out, err := c.Request(command, 2*time.Second)
	return strings.TrimSpace(out), err
}

func (r *LinuxRecovery) ReadState() (RecoveryState, error) {
	var s RecoveryState
	for i, l := range r.Spec.Links {
		status, err := r.ctrl(i, "STATUS")
		if err != nil {
			return s, err
		}
		fields := exactLines([]byte(status))
		if (fields["num_links"] != "0" && fields["num_links"] != "1" && fields["num_links"] != "2") || fields["link_id"] != strconv.Itoa(l.ID) || !strings.EqualFold(fields["link_addr"], l.Address) || fields["freq"] != strconv.Itoa(l.Frequency) {
			return s, ErrLinuxOwnership
		}
		if fields["state"] == "ENABLED" {
			s.MemberEnabled[i] = true
		} else if fields["state"] != "DISABLED" {
			return s, ErrLinuxOwnership
		}
		if fields["num_links"] == "0" && s.MemberEnabled[i] {
			return s, ErrLinuxOwnership
		}
		first, err := r.ctrl(i, "STA-FIRST")
		if err != nil {
			return s, err
		}
		// hostapd reports FAIL for STA-FIRST on an administratively
		// disabled member; the surviving member and kernel table remain
		// independently checked below.
		if first == "FAIL" && !s.MemberEnabled[i] {
			first = ""
		}
		if first == "FAIL" {
			return s, ErrLinuxOwnership
		}
		if first != "" {
			s.Clients++
			if !strings.HasPrefix(strings.ToLower(first), strings.ToLower(r.Spec.LeafMAC)+"\n") {
				s.ForeignClients++
			} else {
				flags := exactLines([]byte(first))["flags"]
				s.ProtectedLeaf[i] = strings.Contains(flags, "[AUTH]") && strings.Contains(flags, "[ASSOC]") && strings.Contains(flags, "[AUTHORIZED]") && strings.Contains(flags, "[MFP]")
			}
			next, err := r.ctrl(i, "STA-NEXT "+r.Spec.LeafMAC)
			if err != nil || next != "" {
				s.ForeignClients++
			}
		}
	}
	// Kernel station enumeration independently catches a station omitted by a
	// stale hostapd table. Preserve a protected association only when
	// the kernel independently confirms that same associated PMF leaf.
	stations, err := r.localCmd("iw", "dev", r.Spec.MLD, "station", "dump")
	if err != nil {
		return s, err
	}
	s.countKernelStations(stations, r.Spec.LeafMAC)
	return s, nil
}

func (s *RecoveryState) countKernelStations(stations []byte, leaf string) {
	var match, associated, authorized, pmf bool
	count := 0
	for _, line := range strings.Split(string(stations), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "Station" {
			s.Clients++
			count++
			match = strings.EqualFold(fields[1], leaf)
			if !match {
				s.ForeignClients++
			}
		} else if match {
			switch fields[0] {
			case "associated:":
				associated = fields[1] == "yes"
			case "authorized:":
				authorized = fields[1] == "yes"
			case "MFP:":
				pmf = fields[1] == "yes"
			}
		}
	}
	s.KernelProtectedLeaf = count == 1 && match && associated && authorized && pmf
}

func (r *LinuxRecovery) VerifyFallback() error {
	f := r.Spec.Fallback
	info, err := r.localCmd("iw", "dev", f.Interface, "info")
	if err != nil || !exactIWInfo(info, f.IfIndex, f.Phy, f.MAC, "AP") || !bytes.Contains(info, []byte(fmt.Sprintf("(%d MHz)", f.Frequency))) {
		return ErrLinuxOwnership
	}
	link, err := r.localCmd("ip", "-o", "link", "show", f.Interface)
	if err != nil || !bytes.Contains(link, []byte(" master "+f.Bridge+" ")) {
		return ErrLinuxOwnership
	}
	path, err := r.localCmd("ip", "-4", "route", "get", f.Target, "from", f.Source)
	if err != nil || !iproute.MatchesLookup(string(path), f.Bridge, f.Source, f.Target) {
		return errors.New("fallback bridge route changed")
	}
	addr, err := r.localCmd("ip", "-4", "addr", "show", "dev", f.Bridge)
	if err != nil || !bytes.Contains(addr, []byte("inet "+f.Source+"/")) {
		return errors.New("fallback source not on owned bridge")
	}
	stations, err := r.localCmd("iw", "dev", f.Interface, "station", "dump")
	peerCount, auth, pmf := 0, false, false
	for _, line := range strings.Split(string(stations), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "Station":
			peerCount++
			if !strings.EqualFold(fields[1], f.PeerMAC) {
				return errors.New("foreign fallback station")
			}
		case "authorized:":
			auth = fields[1] == "yes"
		case "MFP:":
			pmf = fields[1] == "yes"
		}
	}
	if err != nil || peerCount != 1 || !auth || !pmf {
		return errors.New("fallback peer not sole authorized PMF station")
	}
	ping := func() error {
		_, err := r.localCmd("ping", "-q", "-c", "1", "-W", "1", "-I", f.Source, f.Target)
		return err
	}
	if !iproute.ResolveBridgeEgress(string(path), f.Source, f.Target, f.Bridge, f.Interface, r.localCmd, func() { _ = ping() }) {
		return errors.New("fallback packet egress is not owned AP")
	}
	neigh, err := r.localCmd("ip", "-4", "neigh", "show", "to", f.Target, "dev", f.Bridge)
	if err != nil || !bytes.Contains(bytes.ToLower(neigh), []byte("lladdr "+strings.ToLower(f.PeerMAC)+" ")) {
		return errors.New("fallback next hop MAC changed")
	}
	if err := ping(); err != nil {
		return errors.New("independent fallback forwarding failed")
	}
	if !iproute.BridgeEgress(string(path), f.Source, f.Target, f.Bridge, f.Interface, r.localCmd) {
		return errors.New("fallback packet egress changed after forwarding reply")
	}
	return nil
}

func (r *LinuxRecovery) EnableMember(i int) error { return r.ok(i, "ENABLE") }
func (r *LinuxRecovery) DisableMLD() error        { return r.setMLD(false) }
func (r *LinuxRecovery) EnableMLD() error         { return r.setMLD(true) }
func (r *LinuxRecovery) setMLD(enable bool) error {
	switch r.Spec.ControlBackend {
	case "", "grouped":
		if enable {
			return r.ok(0, "ENABLE_MLD")
		}
		return r.ok(0, "DISABLE_MLD")
	case "per_member":
		return setRecoveryMembers(r, [2]int{r.Spec.Links[0].ID, r.Spec.Links[1].ID}, enable)
	default:
		return ErrLinuxOwnership
	}
}

func (r *LinuxRecovery) ok(i int, command string) error {
	out, err := r.ctrl(i, command)
	if err != nil {
		return err
	}
	if out != "OK" {
		return fmt.Errorf("%s not acknowledged", command)
	}
	if command == "DISABLE" && r.Spec.ControlBackend == "per_member" {
		recoveryAfterDisableHook()
	}
	return nil
}

type enableGuard struct {
	dir      string
	pid      int
	start    uint64
	deadline time.Time
	lock     *os.File
}

func (g *enableGuard) Verify() error {
	if g.lock == nil || !time.Now().Before(g.deadline) {
		return errors.New("enable guard expired")
	}
	b, err := os.ReadFile(filepath.Join(g.dir, "ready"))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(b)) != fmt.Sprintf("%d %d", g.pid, g.start) {
		return ErrLinuxOwnership
	}
	start, err := processStartTicks(g.pid)
	if err != nil || start != g.start {
		return ErrLinuxOwnership
	}
	return nil
}
func (g *enableGuard) Disarm() error {
	if err := os.WriteFile(filepath.Join(g.dir, "disarm"), []byte("done\n"), 0600); err != nil {
		return err
	}
	if g.lock != nil {
		_ = syscall.Flock(int(g.lock.Fd()), syscall.LOCK_UN)
		_ = g.lock.Close()
		g.lock = nil
	}
	for i := 0; i < 30; i++ {
		start, err := processStartTicks(g.pid)
		if err != nil || start != g.start {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("enable watcher did not exit after disarm")
}

func recoveryLockPath(specPath string) string {
	return filepath.Join(filepath.Dir(specPath), ".cameshd-ap-recovery.lock")
}

func tryRecoveryLock(specPath string) (*os.File, error) {
	path := recoveryLockPath(specPath)
	if st, err := os.Lstat(path); err == nil {
		owner, ok := st.Sys().(*syscall.Stat_t)
		if !ok || owner.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
			return nil, ErrLinuxOwnership
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (r *LinuxRecovery) ArmEnableGuard() (Guard, error) {
	if r.GuardDir == "" || filepath.Dir(r.GuardDir) != filepath.Dir(r.SpecPath) {
		return nil, ErrLinuxOwnership
	}
	lock, err := tryRecoveryLock(r.SpecPath)
	if err != nil {
		return nil, fmt.Errorf("owned MLD transaction busy: %w", err)
	}
	armed := false
	defer func() {
		if !armed {
			_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
			_ = lock.Close()
		}
	}()
	if err := os.Mkdir(r.GuardDir, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(r.GuardDir)
	if err != nil || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, ErrLinuxOwnership
	}
	start, err := processStartTicks(os.Getpid())
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(r.GuardDir, "foreground"), []byte(fmt.Sprintf("%d %d\n", os.Getpid(), start)), 0600); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "root-ap", "mlo-recover-watch", "-spec", r.SpecPath, "-guard", r.GuardDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	log, err := os.OpenFile(filepath.Join(r.GuardDir, "watch.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// The watcher writes its own PID/start tick after checking ownership.
	for i := 0; i < 30; i++ {
		b, e := os.ReadFile(filepath.Join(r.GuardDir, "ready"))
		if e == nil {
			parts := strings.Fields(string(b))
			if len(parts) == 2 {
				p, _ := strconv.Atoi(parts[0])
				t, _ := strconv.ParseUint(parts[1], 10, 64)
				g := &enableGuard{dir: r.GuardDir, pid: p, start: t, deadline: time.Now().Add(7 * time.Second), lock: lock}
				if g.Verify() == nil {
					armed = true
					return g, nil
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("enable watcher did not arm")
}

// RunEnableWatch is the detached fail-safe action. It can only enable the
// original owner after the foreground supervisor crashes or misses its
// deadline; it never disables or deletes an AP.
func RunEnableWatch(ctx context.Context, specPath, guardDir string) error {
	s, err := ReadRecoverySpec(specPath)
	if err != nil {
		return err
	}
	r := &LinuxRecovery{Spec: s, SpecPath: specPath, GuardDir: guardDir}
	if err := r.VerifyOwner(); err != nil {
		return err
	}
	if filepath.Dir(guardDir) != filepath.Dir(specPath) {
		return ErrLinuxOwnership
	}
	b, err := privateRootFile(filepath.Join(guardDir, "foreground"), 128)
	if err != nil {
		return err
	}
	parts := strings.Fields(string(b))
	if len(parts) != 2 {
		return ErrLinuxOwnership
	}
	foregroundPID, e1 := strconv.Atoi(parts[0])
	foregroundStart, e2 := strconv.ParseUint(parts[1], 10, 64)
	if e1 != nil || e2 != nil || foregroundPID <= 1 || foregroundPID != os.Getppid() {
		return ErrLinuxOwnership
	}
	owner, err := os.FindProcess(foregroundPID)
	if err != nil {
		return err
	}
	defer owner.Release()
	// FindProcess can fall back to a numeric PID on older Linux kernels.
	// Arm only with an actual process handle that cannot target a reused PID.
	// The interface keeps earlier Go toolchains usable for the rest of cameshd.
	handle, ok := any(owner).(interface{ WithHandle(func(uintptr)) error })
	if !ok || handle.WithHandle(func(uintptr) {}) != nil {
		return errors.New("AP recovery watchdog requires Linux process handle support")
	}
	if start, e := processStartTicks(foregroundPID); e != nil || start != foregroundStart {
		return ErrLinuxOwnership
	}
	start, err := processStartTicks(os.Getpid())
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(guardDir, "ready"), []byte(fmt.Sprintf("%d %d\n", os.Getpid(), start)), 0600); err != nil {
		return err
	}
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(guardDir, "disarm")); err == nil {
				return nil
			}
		case <-timer.C:
			if _, err := os.Stat(filepath.Join(guardDir, "disarm")); err == nil {
				return nil
			}
			var lock *os.File
			for attempt := 0; attempt < 30; attempt++ {
				lock, err = tryRecoveryLock(specPath)
				if err == nil {
					break
				}
				if _, e := os.Stat(filepath.Join(guardDir, "disarm")); e == nil {
					return nil
				}
				if attempt == 0 {
					if start, e := processStartTicks(foregroundPID); e == nil && start == foregroundStart {
						_ = owner.Kill()
					}
				}
				time.Sleep(100 * time.Millisecond)
			}
			if lock == nil {
				return errors.New("enable watcher could not take owned MLD lock")
			}
			defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
			if _, e := os.Stat(filepath.Join(guardDir, "disarm")); e == nil {
				return nil
			}
			if err := r.VerifyOwner(); err != nil {
				return err
			}
			state, err := r.ReadState()
			if err != nil || state.ForeignClients != 0 {
				return ErrLinuxOwnership
			}
			if state.MemberEnabled[0] && state.MemberEnabled[1] {
				return nil
			}
			if s.ControlBackend != "per_member" && state.MemberEnabled[0] != state.MemberEnabled[1] {
				for i, enabled := range state.MemberEnabled {
					if !enabled {
						if err := r.EnableMember(i); err != nil {
							return err
						}
					}
				}
			}
			if err := r.EnableMLD(); err != nil {
				return err
			}
			if err := r.VerifyOwner(); err != nil {
				return err
			}
			state, err = r.ReadState()
			if err != nil || !state.MemberEnabled[0] || !state.MemberEnabled[1] || state.ForeignClients != 0 {
				return errors.New("enable watcher could not verify restored members")
			}
			return nil
		}
	}
}
