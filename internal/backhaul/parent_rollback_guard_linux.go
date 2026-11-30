//go:build linux

package backhaul

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
)

// ParentRollbackSpec contains no credential. Its exact profile fingerprints
// prevent a delayed guard from selecting a reused or foreign network ID.
type ParentRollbackSpec struct {
	BootID         string
	IfName         string
	IfIndex        int
	GlobalCtrl     string
	OldID          string
	TargetID       string
	Old            ParentAssociation
	Target         ParentAssociation
	OldProfile     parentProfileFingerprint
	NewProfile     parentProfileFingerprint
	DeadlineUptime time.Duration
}

type parentProfileFingerprint struct {
	SSID, KeyMgmt, PMF, BSSID string
}

func routerBootID() (string, error) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if len(id) != 36 {
		return "", ErrParentTrialInvalid
	}
	return id, nil
}

// Router wall time can step when GNSS or NTP returns during a parent trial.
// Both processes compare the deadline against the same kernel boot clock.
func parentGuardUptime() (time.Duration, error) {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0, ErrParentTrialInvalid
	}
	d, err := time.ParseDuration(fields[0] + "s")
	if err != nil || d < 0 {
		return 0, ErrParentTrialInvalid
	}
	return d, nil
}

func (s ParentRollbackSpec) validAt(now time.Duration) bool {
	return s.BootID != "" && s.IfName != "" && !strings.ContainsAny(s.IfName, "/ \t\n") &&
		s.IfIndex > 0 && s.GlobalCtrl != "" && s.OldID != "" && s.TargetID != "" &&
		s.OldID != s.TargetID && netIDFromReply(s.OldID) == s.OldID &&
		netIDFromReply(s.TargetID) == s.TargetID && validTrialAssociation(s.Old) &&
		validTrialAssociation(s.Target) && s.Old.SSID == s.Target.SSID &&
		s.Old.BSSID != s.Target.BSSID && s.OldProfile.SSID == qc(s.Old.SSID) &&
		s.NewProfile.SSID == qc(s.Target.SSID) &&
		s.OldProfile.KeyMgmt == "SAE" && s.NewProfile.KeyMgmt == "SAE" &&
		s.OldProfile.PMF == "2" && s.NewProfile.PMF == "2" &&
		strings.EqualFold(s.NewProfile.BSSID, formatCandidateMAC(s.Target.BSSID)) &&
		(s.OldProfile.BSSID == "any" || strings.EqualFold(s.OldProfile.BSSID, formatCandidateMAC(s.Old.BSSID))) &&
		s.DeadlineUptime > now && s.DeadlineUptime-now <= 125*time.Second
}

func readParentProfile(request func(string, time.Duration) (string, error), pfx, id string) (parentProfileFingerprint, error) {
	var fp parentProfileFingerprint
	for _, field := range []struct {
		name string
		dst  *string
	}{
		{"ssid", &fp.SSID}, {"key_mgmt", &fp.KeyMgmt},
		{"ieee80211w", &fp.PMF},
	} {
		value, err := request(pfx+"GET_NETWORK "+id+" "+field.name, 2*time.Second)
		if err != nil || strings.HasPrefix(strings.TrimSpace(value), "FAIL") {
			return parentProfileFingerprint{}, ErrParentTrialInvalid
		}
		*field.dst = strings.TrimSpace(value)
	}
	lock, err := request(pfx+"GET_NETWORK "+id+" bssid", 2*time.Second)
	if err != nil {
		return parentProfileFingerprint{}, err
	}
	fp.BSSID = strings.TrimSpace(lock)
	if fp.BSSID == "FAIL" {
		// QSDK and upstream supplicant return FAIL for an unset BSSID lock.
		// The same reply can mean a missing profile. Confirm the positive
		// "any" value on exactly this ID and SSID before accepting it.
		list, err := request(pfx+"LIST_NETWORKS", 2*time.Second)
		if err != nil || !listedUnpinnedProfile(list, id, fp.SSID) {
			return parentProfileFingerprint{}, ErrParentTrialInvalid
		}
		fp.BSSID = "any"
	}
	return fp, nil
}

func listedUnpinnedProfile(list, id, quotedSSID string) bool {
	lines := strings.Split(strings.TrimRight(list, "\r\n"), "\n")
	if strings.TrimSpace(lines[0]) != "network id / ssid / bssid / flags" {
		return false
	}
	found := false
	for _, line := range lines[1:] {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		if fields[0] != id {
			continue
		}
		if found || len(fields) != 4 || qc(fields[1]) != quotedSSID || fields[2] != "any" {
			return false
		}
		found = true
	}
	return found
}

func (fp parentProfileFingerprint) matchesAssociation(a ParentAssociation) bool {
	return fp.SSID == qc(a.SSID) && fp.KeyMgmt == "SAE" && fp.PMF == "2" &&
		(fp.BSSID == "any" || strings.EqualFold(fp.BSSID, formatCandidateMAC(a.BSSID)))
}

func guardReadback(s ParentRollbackSpec, requireOld bool) (string, error) {
	iface, err := net.InterfaceByName(s.IfName)
	if err != nil || iface.Index != s.IfIndex {
		return "", ErrParentTrialInvalid
	}
	boot, err := routerBootID()
	if err != nil || boot != s.BootID {
		return "", ErrParentTrialInvalid
	}
	conn, err := hostapd.Open(s.GlobalCtrl)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	pfx := "IFNAME=" + s.IfName + " "
	oldFP, err := readParentProfile(conn.Request, pfx, s.OldID)
	if err != nil || oldFP != s.OldProfile {
		return "", ErrParentTrialInvalid
	}
	newFP, err := readParentProfile(conn.Request, pfx, s.TargetID)
	if err != nil || newFP != s.NewProfile {
		return "", ErrParentTrialInvalid
	}
	status, err := conn.Request(pfx+"STATUS", 2*time.Second)
	if err != nil {
		return "", err
	}
	id := statusField(status, "id")
	if requireOld {
		if id != s.OldID || !statusComplete(status) ||
			!guardStatusMatches(status, s.Old) {
			return "", ErrParentTrialInvalid
		}
	} else if id == s.TargetID {
		bssid := statusField(status, "bssid")
		if bssid != "" && bssid != "00:00:00:00:00:00" &&
			!strings.EqualFold(bssid, formatCandidateMAC(s.Target.BSSID)) {
			return "", ErrParentTrialInvalid
		}
	} else if id == "" && (statusField(status, "wpa_state") == "DISCONNECTED" ||
		statusField(status, "wpa_state") == "SCANNING") {
		// A failed association can clear STATUS.id. SELECT_NETWORK disables the
		// previous profile. Validate that selection before recovering from loss.
		list, err := conn.Request(pfx+"LIST_NETWORKS", 2*time.Second)
		if err != nil || !onlyGuardTargetSelected(list, s) {
			return "", ErrParentTrialInvalid
		}
	} else if id != s.OldID {
		return "", ErrParentTrialInvalid
	}
	return id, nil
}

// This recovery path is deliberately limited to two exact profiles. A third
// network or a change in the selected profile makes the selection ambiguous.
func onlyGuardTargetSelected(list string, s ParentRollbackSpec) bool {
	lines := strings.Split(strings.TrimRight(list, "\r\n"), "\n")
	if len(lines) != 3 || strings.TrimSpace(lines[0]) != "network id / ssid / bssid / flags" {
		return false
	}
	var old, target bool
	for _, row := range lines[1:] {
		f := strings.Split(strings.TrimSuffix(row, "\r"), "\t")
		if len(f) != 4 || f[1] != s.Old.SSID {
			return false
		}
		switch f[0] {
		case s.OldID:
			old = strings.EqualFold(f[2], s.OldProfile.BSSID) && f[3] == "[DISABLED]"
		case s.TargetID:
			target = strings.EqualFold(f[2], s.NewProfile.BSSID) && (f[3] == "" || f[3] == "[TEMP-DISABLED]")
		}
	}
	return old && target
}

func guardStatusMatches(status string, a ParentAssociation) bool {
	freq, err := strconv.ParseUint(statusField(status, "freq"), 10, 16)
	return err == nil && uint16(freq) == a.FrequencyMHz &&
		statusField(status, "ssid") == a.SSID &&
		strings.EqualFold(statusField(status, "bssid"), formatCandidateMAC(a.BSSID))
}

// SELECT_NETWORK can reconnect an unpinned source profile to the very BSS
// whose forwarding failed. Steer that association back once, preserving the
// original profile policy. Only the exact completed source association ends
// recovery, including when the daemon selected the old ID before it died.
func awaitParentReturn(ctx context.Context, request func(string, time.Duration) (string, error),
	pfx, oldID string, old ParentAssociation, failedID string, failed ParentAssociation) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	steered := false
	for ctx.Err() == nil {
		status, err := request(pfx+"STATUS", 2*time.Second)
		if err == nil && statusComplete(status) && statusField(status, "id") == oldID {
			if guardStatusMatches(status, old) {
				return ctx.Err()
			}
			if !steered && failedID != "" && guardStatusMatches(status, failed) {
				source, err := readParentProfile(request, pfx, oldID)
				if err != nil || source.BSSID != "any" || !source.matchesAssociation(old) {
					return ErrParentTrialInvalid
				}
				target, err := readParentProfile(request, pfx, failedID)
				if err != nil || target.BSSID == "any" || !target.matchesAssociation(failed) {
					return ErrParentTrialInvalid
				}
				// Fingerprinting takes several socket reads. Verify the current
				// profile and BSS again immediately before the one-shot command.
				current, err := request(pfx+"STATUS", 2*time.Second)
				if err == nil && ctx.Err() == nil && statusComplete(current) &&
					statusField(current, "id") == oldID && guardStatusMatches(current, failed) {
					steered = true
					// A timeout can follow a successful command. Only STATUS
					// proves completion; never replay an ambiguous request.
					_, _ = request(pfx+"ROAM "+formatCandidateMAC(old.BSSID), 2*time.Second)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

// RunParentRollbackGuard is invoked by a detached copy of wmeshd. It signals
// readiness only after independently verifying old association, both exact
// profiles, interface index, and router boot. On expiry it may SELECT only the
// old profile and steer it back to its previous BSS after a wildcard rejoin.
func RunParentRollbackGuard(encoded string, ready io.Writer) error {
	var s ParentRollbackSpec
	now, err := parentGuardUptime()
	if err != nil || json.Unmarshal([]byte(encoded), &s) != nil || !s.validAt(now) {
		return ErrParentTrialInvalid
	}
	if _, err := guardReadback(s, true); err != nil {
		return err
	}
	now, err = parentGuardUptime()
	if err != nil || !s.validAt(now) {
		return ErrParentTrialInvalid
	}
	if _, err := ready.Write([]byte{1}); err != nil {
		return err
	}
	for now < s.DeadlineUptime {
		time.Sleep(min(time.Second, s.DeadlineUptime-now))
		now, err = parentGuardUptime()
		if err != nil {
			break // Already armed. Attempt the ownership-checked restore immediately.
		}
	}
	// Recheck ownership before restoring the selected profile.
	id, err := guardReadback(s, false)
	if err != nil {
		return err
	}
	conn, err := hostapd.Open(s.GlobalCtrl)
	if err != nil {
		return err
	}
	defer conn.Close()
	pfx := "IFNAME=" + s.IfName + " "
	if id != s.OldID {
		if err := conn.RequestOK(pfx+"SELECT_NETWORK "+s.OldID, 2*time.Second); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return awaitParentReturn(ctx, conn.Request, pfx, s.OldID, s.Old, s.TargetID, s.Target)
}

// DetachedParentGuard is a separate process, not a goroutine in the daemon.
type DetachedParentGuard struct{ cmd *exec.Cmd }

func (g *DetachedParentGuard) Disarm() {
	if g == nil || g.cmd == nil || g.cmd.Process == nil {
		return
	}
	_ = g.cmd.Process.Kill()
	_ = g.cmd.Wait()
}

func StartDetachedParentGuard(s ParentRollbackSpec) (*DetachedParentGuard, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return startDetachedParentGuardWith(exe, []string{"_parent-rollback-guard"}, s)
}

func startDetachedParentGuardWith(exe string, prefix []string, s ParentRollbackSpec) (*DetachedParentGuard, error) {
	now, err := parentGuardUptime()
	if err != nil || !s.validAt(now) {
		return nil, ErrParentTrialInvalid
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, append(prefix, string(encoded))...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stderr, err = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	defer cmd.Stderr.(*os.File).Close()
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ready := make(chan error, 1)
	go func() {
		var b [1]byte
		_, err := io.ReadFull(pipe, b[:])
		if err == nil && b[0] != 1 {
			err = ErrParentTrialInvalid
		}
		ready <- err
	}()
	select {
	case err := <-ready:
		if err == nil {
			return &DetachedParentGuard{cmd: cmd}, nil
		}
	case <-time.After(5 * time.Second):
		err = errors.New("backhaul: detached guard readiness timeout")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return nil, fmt.Errorf("backhaul: cannot arm detached guard: %w", err)
}
