//go:build linux

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/hostapd"
)

const (
	managedTimeout        = 400 * time.Millisecond
	managedActionTimeout  = 1200 * time.Millisecond
	nativeHandoffGrace    = 900 * time.Millisecond
	nativeSAEAttemptGrace = 400 * time.Millisecond
	nativeAttemptProbe    = 80 * time.Millisecond
)

type managedControl interface {
	Request(string, time.Duration) (string, error)
}

type managedStation struct {
	ctrl                                   managedControl
	id, networkName, stationMAC, ssid, akm string
}

func (m managedStation) requiredAKM() string {
	if m.akm == "FT-SAE" {
		return "FT-SAE"
	}
	return "SAE"
}

func roamField(reply, name string) string {
	value := ""
	for _, line := range strings.Split(reply, "\n") {
		if v, ok := strings.CutPrefix(line, name+"="); ok {
			if value != "" {
				return ""
			}
			value = v
		}
	}
	return value
}

func (m managedStation) read(cmd string) string {
	s, err := m.ctrl.Request(cmd, managedTimeout)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func (m managedStation) sameProfile() bool {
	return m.networkName != "" && m.read("GET_NETWORK "+m.id+" ssid") == m.networkName &&
		m.read("GET_NETWORK "+m.id+" key_mgmt") == m.requiredAKM() && m.read("GET_NETWORK "+m.id+" ieee80211w") == "2"
}

func (m managedStation) complete(status, bssid string) bool {
	return roamField(status, "wpa_state") == "COMPLETED" && roamField(status, "id") == m.id &&
		roamField(status, "address") == m.stationMAC && roamField(status, "ssid") == m.ssid &&
		roamField(status, "key_mgmt") == m.requiredAKM() && roamField(status, "pmf") == "2" &&
		roamField(status, "bssid") == bssid
}

func nativeHandoffPending(akm, status, source, target string, observedTargetAttempt bool) bool {
	state, peer := roamField(status, "wpa_state"), roamField(status, "bssid")
	if state == "COMPLETED" {
		return peer == source && (akm == "FT-SAE" || observedTargetAttempt)
	}
	switch state {
	case "SCANNING", "AUTHENTICATING", "ASSOCIATING", "ASSOCIATED", "4WAY_HANDSHAKE", "GROUP_HANDSHAKE":
		return akm == "FT-SAE" || observedTargetAttempt || peer == target
	case "DISCONNECTED":
		return observedTargetAttempt
	}
	return false
}

// BTM acceptance and starting the rollback process can both race the native
// handshake. Share one deadline across both observations so a stalled target
// still gets one guarded recovery, without interrupting a healthy handoff.
func nativeObservationDeadline(accepted time.Time, akm string, fourWayProgress bool) time.Time {
	if akm == "FT-SAE" || fourWayProgress {
		return accepted.Add(nativeHandoffGrace)
	}
	return accepted.Add(nativeSAEAttemptGrace)
}

func (m managedStation) observeNative(source, target string, accepted time.Time, observedTargetAttempt bool) (bool, error) {
	fourWayProgress := false
	for {
		s := m.read("STATUS")
		if m.complete(s, target) {
			return true, nil
		}
		if roamField(s, "address") != m.stationMAC {
			return false, errors.New("station interface changed")
		}
		if id := roamField(s, "id"); id != "" && id != m.id {
			return false, errors.New("another profile is active")
		}
		peer := roamField(s, "bssid")
		if peer != "" && peer != source && peer != target {
			return false, errors.New("station moved to another BSS")
		}
		state := roamField(s, "wpa_state")
		if observedTargetAttempt && peer == target && roamField(s, "id") == m.id &&
			(state == "4WAY_HANDSHAKE" || state == "GROUP_HANDSHAKE") &&
			(roamField(s, "ssid") == "" || roamField(s, "ssid") == m.ssid) &&
			(roamField(s, "key_mgmt") == "" || roamField(s, "key_mgmt") == m.requiredAKM()) &&
			(roamField(s, "pmf") == "" || roamField(s, "pmf") == "2") {
			fourWayProgress = true
		}
		pending := nativeHandoffPending(m.requiredAKM(), s, source, target, observedTargetAttempt)
		if peer == target && !pending {
			return false, errors.New("unexpected association state at target")
		}
		remaining := time.Until(nativeObservationDeadline(accepted, m.requiredAKM(), fourWayProgress))
		if !pending || remaining <= 0 {
			if peer == target && (roamField(s, "id") != m.id || roamField(s, "ssid") != m.ssid) {
				return false, errors.New("target profile identity unconfirmed")
			}
			return false, nil
		}
		time.Sleep(min(30*time.Millisecond, remaining))
	}
}

func (m managedStation) restore(target string) error {
	if !m.sameProfile() {
		return errors.New("station profile changed during handoff")
	}
	query := "GET_NETWORK " + m.id + " bssid"
	switch m.read(query) {
	case target:
		if m.read("SET_NETWORK "+m.id+" bssid any") != "OK" || m.read(query) != "FAIL" {
			return errors.New("could not restore unpinned policy")
		}
	case "FAIL": // unset BSSID on this existing, verified network
	default:
		return errors.New("BSSID pin changed externally")
	}
	s := m.read("STATUS")
	if roamField(s, "address") != m.stationMAC {
		return errors.New("station identity changed during handoff")
	}
	if roamField(s, "wpa_state") == "DISCONNECTED" && m.read("RECONNECT") != "OK" {
		return errors.New("could not resume station")
	}
	return nil
}

var selectionLine = regexp.MustCompile(`^WNM: Transition to BSS ([[:xdigit:]:]{17}) based on BSS Transition Management Request \(old BSSID ([[:xdigit:]:]{17}) after_new_scan=[01]\)$`)
var responseLine = regexp.MustCompile(`^WNM: Send BSS Transition Management Response to ([[:xdigit:]:]{17}) dialog_token=([0-9]{1,3}) status=0 reason=0 delay=0$`)
var nativeAttemptLine = regexp.MustCompile(`^Trying to associate with ([[:xdigit:]:]{17}) \([^\r\n]{0,160}freq=([0-9]{4,5}) MHz\)$`)

type managedSelection struct {
	source, target string
	targetFreq     int
	selected       time.Time
	accepted       time.Time
	targetAttempt  bool
}

func (s *managedSelection) observe(line string, now time.Time) bool {
	if strings.HasPrefix(line, "WNM: Transition to BSS ") {
		s.selected = time.Time{}
		m := selectionLine.FindStringSubmatch(line)
		if m == nil {
			return false
		}
		if m[1] == s.target && m[2] == s.source {
			s.selected = now
		}
		return false
	}
	if strings.HasPrefix(line, "WNM: Send BSS Transition Management Response") {
		at := s.selected
		s.selected = time.Time{}
		m := responseLine.FindStringSubmatch(line)
		if m == nil || m[1] != s.source || at.IsZero() || now.Before(at) || now.Sub(at) > time.Second {
			return false
		}
		token, _ := strconv.Atoi(m[2])
		if token > 0 && token <= 255 {
			s.accepted = now
			return true
		}
		return false
	}
	return false
}

// Only a local supplicant DEBUG record after this exact accepted selection
// can extend the native handoff window. A foreign target aborts without a
// forced disconnect; a stale or wrong-frequency line is never evidence.
func (s *managedSelection) observeAttempt(line string, now time.Time) error {
	if s.accepted.IsZero() || now.Before(s.accepted) || now.Sub(s.accepted) > nativeAttemptProbe {
		return nil
	}
	m := nativeAttemptLine.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	freq, err := strconv.Atoi(m[2])
	if err != nil || !strings.EqualFold(m[1], s.target) || freq != s.targetFreq {
		return errors.New("native attempt to another BSS or frequency")
	}
	s.targetAttempt = true
	return nil
}

// Accept only the supplicant's own DEBUG message prefix. SSID dumps and
// arbitrary strings embedded in other debug messages cannot supply an event.
var managedDebugPrefix = regexp.MustCompile(`^(?:[0-9]+\.[0-9]+: |<[0-9]>)(?:[[:alnum:]_.-]+: )?((?:WNM: |Trying to associate with ).*)$`)

func watchControlTargetAttempt(c *hostapd.Conn, selection *managedSelection) error {
	end := selection.accepted.Add(nativeAttemptProbe)
	for time.Now().Before(end) {
		line, err := c.WaitEvent("", min(10*time.Millisecond, time.Until(end)))
		if errors.Is(err, hostapd.ErrTimeout) {
			continue
		}
		if err != nil {
			return err
		}
		if m := managedDebugPrefix.FindStringSubmatch(line); m != nil {
			if err := selection.observeAttempt(m[1], time.Now()); err != nil || selection.targetAttempt {
				return err
			}
		}
	}
	return nil
}

func watchLogTargetAttempt(reader *bufio.Reader, partial *string, selection *managedSelection) error {
	end := selection.accepted.Add(nativeAttemptProbe)
	for time.Now().Before(end) {
		part, err := reader.ReadSlice('\n')
		if len(part)+len(*partial) > 8192 {
			return errors.New("oversized supplicant record")
		}
		*partial += string(part)
		if err == io.EOF {
			time.Sleep(min(10*time.Millisecond, time.Until(end)))
			continue
		}
		if err != nil {
			return err
		}
		if m := managedDebugPrefix.FindStringSubmatch(strings.TrimSpace(*partial)); m != nil {
			if err := selection.observeAttempt(m[1], time.Now()); err != nil || selection.targetAttempt {
				return err
			}
		}
		*partial = ""
	}
	return nil
}

// A native target completion is a read-only success. Only an observed local
// selection permits the caller to force a disconnect or pin a BSSID.
func waitManagedSelection(socket, logPath string, target *managedSelection, duration time.Duration, nativeReached func() bool) (bool, error) {
	end := time.Now().Add(duration)
	if logPath == "" {
		c, err := hostapd.Open(socket)
		if err != nil {
			return false, err
		}
		defer c.Close()
		if err = c.Attach(managedTimeout); err != nil {
			return false, err
		}
		if err = c.RequestOK("LEVEL 0", managedTimeout); err != nil {
			return false, err
		}
		fmt.Println("managed-roam: armed control monitor")
		for time.Now().Before(end) {
			if nativeReached() {
				return true, nil
			}
			line, err := c.WaitEvent("WNM:", min(100*time.Millisecond, time.Until(end)))
			if errors.Is(err, hostapd.ErrTimeout) {
				continue
			}
			if err != nil {
				return false, err
			}
			if m := managedDebugPrefix.FindStringSubmatch(line); m != nil && target.observe(m[1], time.Now()) {
				return false, watchControlTargetAttempt(c, target)
			}
		}
	} else {
		fi, err := os.Lstat(filepath.Dir(logPath))
		if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0700 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
			return false, errors.New("selection log directory must be private and root-owned")
		}
		f, err := os.OpenFile(logPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return false, err
		}
		defer f.Close()
		fi, err = f.Stat()
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
			return false, errors.New("selection log must be a private root-owned regular file")
		}
		if _, err = f.Seek(0, io.SeekEnd); err != nil {
			return false, err
		}
		fmt.Println("managed-roam: armed private supplicant monitor")
		reader := bufio.NewReaderSize(f, 8192)
		var partial string
		var nextNativePoll time.Time
		for time.Now().Before(end) {
			// DEBUG output can be dense. Parse every event, but bound control
			// requests so monitoring does not compete with the handoff.
			if now := time.Now(); !now.Before(nextNativePoll) {
				nextNativePoll = now.Add(100 * time.Millisecond)
				if nativeReached() {
					return true, nil
				}
			}
			part, err := reader.ReadSlice('\n')
			if len(part)+len(partial) > 8192 {
				return false, errors.New("oversized supplicant record")
			}
			partial += string(part)
			if err == io.EOF {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			if err != nil {
				return false, err
			}
			m := managedDebugPrefix.FindStringSubmatch(strings.TrimSpace(partial))
			partial = ""
			if m != nil && target.observe(m[1], time.Now()) {
				return false, watchLogTargetAttempt(reader, &partial, target)
			}
		}
	}
	if nativeReached() {
		return true, nil
	}
	return false, errors.New("no fresh accepted transition to the selected target")
}

// Supplicant replies are untagged. A private return address per command keeps a
// late reply to a timed-out mutation out of subsequent ownership checks.
type managedSocket struct {
	path     string
	identity os.FileInfo
}

func (s *managedSocket) Request(cmd string, timeout time.Duration) (string, error) {
	c, err := hostapd.Open(s.path)
	if err != nil {
		return "", err
	}
	defer c.Close()
	fi, err := os.Lstat(s.path)
	if err != nil || !os.SameFile(s.identity, fi) {
		return "", errors.New("station control socket replaced")
	}
	return c.Request(cmd, timeout)
}

func openManagedStation(socket string) (*managedSocket, *net.Interface, error) {
	fi, err := os.Lstat(socket)
	if os.Geteuid() != 0 || !filepath.IsAbs(socket) || err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, nil, errors.New("requires root and a root-owned station control socket")
	}
	iface, err := net.InterfaceByName(filepath.Base(socket))
	if err != nil {
		return nil, nil, err
	}
	return &managedSocket{path: socket, identity: fi}, iface, nil
}

func managedRollbackChild(socket, id, network, mac, target, akm string) error {
	if akm != "SAE" && akm != "FT-SAE" {
		return errors.New("invalid protected station suite")
	}
	// Hold a handle to the exact caller. On Linux os.FindProcess uses a pidfd
	// when available; the parent relationship below also protects old kernels.
	parentPID := os.Getppid()
	owner, err := os.FindProcess(parentPID)
	if err != nil {
		return err
	}
	defer owner.Release()
	self, err := os.Stat("/proc/self/exe")
	if err != nil {
		return err
	}
	ownerExe, err := os.Stat(fmt.Sprintf("/proc/%d/exe", parentPID))
	if err != nil || parentPID <= 1 || !os.SameFile(self, ownerExe) {
		return errors.New("rollback owner is not cameshd")
	}
	pipe := os.NewFile(3, "owner")
	ack := os.NewFile(4, "ready")
	if pipe == nil || ack == nil {
		return errors.New("missing rollback pipes")
	}
	defer pipe.Close()
	defer ack.Close()
	c, iface, err := openManagedStation(socket)
	if err != nil {
		return err
	}
	m := managedStation{ctrl: c, id: id, networkName: network, stationMAC: mac, akm: akm}
	if iface.HardwareAddr.String() != mac || !m.sameProfile() || m.read("GET_NETWORK "+id+" bssid") != "FAIL" {
		return errors.New("rollback profile changed")
	}
	// The parent's death closes its pipe. A wedged parent also loses its
	// lease without relying on an operator or on the station's IP path.
	var signal [1]byte
	done := make(chan bool, 1)
	go func() { n, _ := pipe.Read(signal[:]); done <- n == 1 && signal[0] == 'D' }()
	if _, err = ack.Write([]byte("R")); err != nil {
		return err
	}
	select {
	case disarmed := <-done:
		if disarmed {
			return nil
		}
	case <-time.After(15 * time.Second):
		// A suspended owner must not resume and set the pin after rollback.
		if os.Getppid() == parentPID {
			if err := owner.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				return errors.New("cannot revoke expired handoff")
			}
		}
	}
	return m.restore(target)
}

// A delayed or missing DISCONNECT acknowledgement is indeterminate. Confirm
// the outcome on fresh sockets without repeating the mutation.
func (m managedStation) disconnect() error {
	reply, err := m.ctrl.Request("DISCONNECT", managedActionTimeout)
	timedOut := errors.Is(err, hostapd.ErrTimeout)
	switch {
	case err != nil && !timedOut:
		return fmt.Errorf("disconnect request: %w", err)
	case err == nil && strings.TrimSpace(reply) != "OK":
		return fmt.Errorf("disconnect refused: %q", strings.TrimSpace(reply))
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		s, err := m.ctrl.Request("STATUS", min(managedTimeout, remaining))
		if err == nil {
			if roamField(s, "address") != m.stationMAC {
				return errors.New("station identity changed during disconnect")
			}
			if id := roamField(s, "id"); id != "" && id != m.id {
				return errors.New("another profile is active during disconnect")
			}
			if roamField(s, "wpa_state") == "DISCONNECTED" {
				if !m.sameProfile() || m.read("GET_NETWORK "+m.id+" bssid") != "FAIL" {
					return errors.New("disconnected network ownership unconfirmed")
				}
				if timedOut {
					fmt.Fprintln(os.Stderr, "managed-roam: disconnect acknowledgement timed out; disconnected state verified")
				}
				return nil
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if timedOut {
		return errors.New("disconnect acknowledgement timed out and disconnected state unconfirmed")
	}
	return errors.New("disconnect acknowledged but disconnected state unconfirmed")
}

func (m managedStation) recover(socket, source, target string, selection *managedSelection, lock *os.File) (err error) {
	if !m.sameProfile() || m.read("GET_NETWORK "+m.id+" bssid") != "FAIL" {
		return errors.New("network changed before recovery")
	}
	if selection == nil || selection.accepted.IsZero() {
		return errors.New("accepted transition missing before recovery")
	}
	if completed, err := m.observeNative(source, target, selection.accepted, selection.targetAttempt); err != nil || completed {
		if completed {
			fmt.Println("managed-roam: native target authorized")
		}
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	a, b, err := os.Pipe()
	if err != nil {
		return err
	}
	defer a.Close()
	defer b.Close()
	cmd := exec.Command("/proc/self/exe", "managed-roam", "--rollback-child", socket, m.id, m.networkName, m.stationMAC, target, m.requiredAKM())
	// Keep the same advisory lock held through rollback if the caller dies.
	cmd.ExtraFiles = []*os.File{r, b, lock}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	r.Close()
	b.Close()
	ready := make(chan bool, 1)
	go func() { var v [1]byte; n, _ := a.Read(v[:]); ready <- n == 1 && v[0] == 'R' }()
	select {
	case ok := <-ready:
		if !ok {
			w.Close()
			cmd.Wait()
			return errors.New("rollback guard refused profile")
		}
	case <-time.After(3 * time.Second):
		w.Close()
		cmd.Wait()
		return errors.New("rollback guard did not arm")
	}
	var mutationStarted bool
	defer func() {
		var restored error
		if mutationStarted {
			restored = m.restore(target)
		}
		if restored == nil {
			_, _ = w.Write([]byte("D"))
		}
		w.Close()
		err = errors.Join(err, restored, cmd.Wait())
	}()
	// Arming the rollback child can itself take long enough for the native
	// handoff to finish. Recheck before the first disruptive command.
	if completed, err := m.observeNative(source, target, selection.accepted, selection.targetAttempt); err != nil || completed {
		if completed {
			fmt.Println("managed-roam: native target authorized")
		}
		return err
	}
	if !m.sameProfile() || m.read("GET_NETWORK "+m.id+" bssid") != "FAIL" {
		return errors.New("network changed before disconnect")
	}
	mutationStarted = true
	if err := m.disconnect(); err != nil {
		return err
	}
	if !m.sameProfile() || m.read("GET_NETWORK "+m.id+" bssid") != "FAIL" {
		return errors.New("network changed after disconnect")
	}
	if m.read("SET_NETWORK "+m.id+" bssid "+target) != "OK" || m.read("GET_NETWORK "+m.id+" bssid") != target || m.read("RECONNECT") != "OK" {
		return errors.New("target reconnect refused")
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if m.complete(m.read("STATUS"), target) {
			return nil
		}
		time.Sleep(40 * time.Millisecond)
	}
	return errors.New("target authorization timed out")
}

func runManagedRoam(args []string) error {
	if len(args) == 7 && args[0] == "--rollback-child" {
		return managedRollbackChild(args[1], args[2], args[3], args[4], args[5], args[6])
	}
	fs := flag.NewFlagSet("managed-roam", flag.ContinueOnError)
	socket := fs.String("socket", "", "managed station supplicant control socket")
	source := fs.String("source", "", "current trusted AP BSSID")
	target := fs.String("target", "", "allowed same-ESS target BSSID")
	logPath := fs.String("selection-log", "", "optional private QSDK supplicant DEBUG file; read only new selection events")
	wait := fs.Duration("wait", 30*time.Second, "maximum time to wait for a protected invitation")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sm, tm := parseMAC(*source), parseMAC(*target)
	if fs.NArg() != 0 || sm == [6]byte{} || tm == [6]byte{} || sm == tm || sm[0]&1 != 0 || tm[0]&1 != 0 || *wait <= 0 || *wait > 2*time.Minute {
		return errors.New("invalid source, target or observation interval")
	}
	*source = net.HardwareAddr(sm[:]).String()
	*target = net.HardwareAddr(tm[:]).String()
	c, iface, err := openManagedStation(*socket)
	if err != nil {
		return err
	}
	lock, err := os.Open(filepath.Dir(*socket))
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another managed roam is active on this supplicant")
	}
	m := managedStation{ctrl: c, stationMAC: iface.HardwareAddr.String()}
	s := m.read("STATUS")
	m.id = roamField(s, "id")
	m.ssid = roamField(s, "ssid")
	m.akm = roamField(s, "key_mgmt")
	id, err := strconv.Atoi(m.id)
	if err != nil || id < 0 || strconv.Itoa(id) != m.id || m.ssid == "" || !m.complete(s, *source) {
		return errors.New("source secured association not confirmed")
	}
	m.networkName = m.read("GET_NETWORK " + m.id + " ssid")
	if m.networkName == "FAIL" || (m.akm != "SAE" && m.akm != "FT-SAE") || !m.sameProfile() || m.read("GET_NETWORK "+m.id+" bssid") != "FAIL" {
		return errors.New("requires an unpinned SAE-only or FT-SAE-only network with required PMF")
	}
	rows := strings.Split(m.read("LIST_NETWORKS"), "\n")
	if len(rows) != 2 || !strings.HasPrefix(rows[1], m.id+"\t") || !strings.Contains(rows[1], "[CURRENT]") {
		return errors.New("requires a single selected managed profile")
	}
	var targetFreq int
	validTarget := func() bool {
		detail := m.read("BSS " + *target)
		freq, err := strconv.Atoi(roamField(detail, "freq"))
		if err != nil || freq <= 0 || (targetFreq != 0 && freq != targetFreq) {
			return false
		}
		if m.akm == "FT-SAE" {
			if !backhaul.ProtectedFTSAEPair(m.read("BSS "+*source), detail, sm, tm, m.ssid, 2*time.Minute) {
				return false
			}
		} else if !backhaul.ProtectedSAENeighbor(detail, tm, m.ssid, 2*time.Minute) {
			return false
		}
		targetFreq = freq
		return true
	}
	if !validTarget() {
		return errors.New("target SAE/PMF neighbor could not be verified")
	}
	selection := &managedSelection{source: *source, target: *target, targetFreq: targetFreq}
	native, err := waitManagedSelection(*socket, *logPath, selection, *wait, func() bool {
		return m.complete(m.read("STATUS"), *target) && m.sameProfile() &&
			m.read("GET_NETWORK "+m.id+" bssid") == "FAIL" && validTarget()
	})
	if err != nil {
		return err
	}
	if native {
		fmt.Println("managed-roam: native protected target reached without recovery")
		return nil
	}
	if !validTarget() {
		return errors.New("target neighbor changed")
	}
	if err = m.recover(*socket, *source, *target, selection, lock); err != nil {
		return err
	}
	if !m.complete(m.read("STATUS"), *target) || m.read("GET_NETWORK "+m.id+" bssid") != "FAIL" {
		return errors.New("final target or restored policy unconfirmed")
	}
	fmt.Println("managed-roam: authorized target with unpinned network policy")
	return nil
}
