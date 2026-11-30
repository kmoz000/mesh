//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/backhaul"
)

type relaySpec struct {
	SingleOnly                        bool
	Station, RootIP, SourceIP, Marker string
	BootID, Profile, SSID, BSSID      string
	Ifindex                           int
	Frequency                         uint16
}

func (s spec) extraArgs() []string {
	r := s.Relay
	if r == nil {
		return addArgs
	}
	args := []string{"-protocol-v3-experimental", "-parent-trial-experimental", "-parent-trial-discovered-target-experimental", "-parent-trial-root-ip", r.RootIP, "-parent-trial-discover-source"}
	if r.Marker != "" {
		args = append(args, "-parent-trial-owner-marker", r.Marker)
	}
	return args
}

func (r *relaySpec) registration(i instance) error {
	a := i.Command
	if len(a) != 14 || a[0] != live || a[1] != "agent" || a[2] != "-net" || a[4] != "-controller-id" || a[6] != "-key-file" || a[7] != "/etc/wmeshd/control.key" || a[8] != "-key-id" || a[9] != "1" || a[10] != "-status" || a[11] != status || a[12] != "-id" || a[5] == a[13] || !regexp.MustCompile("^[a-f0-9]{16}$").MatchString(a[3]) || !regexp.MustCompile("^[a-f0-9]{32}$").MatchString(a[5]) || !regexp.MustCompile("^[a-f0-9]{32}$").MatchString(a[13]) || i.Respawn.Timeout != 5 || i.Respawn.Retry < 3 {
		return errors.New("unexpected T2 relay registration")
	}
	if !regexp.MustCompile("^[[:alnum:]_][[:alnum:]_.-]{0,14}$").MatchString(r.Station) {
		return errors.New("invalid relay station")
	}
	// The physical T2 has fifteen existing settings, including its live MLO
	// preference. Preserve every value through procd and reject other actors.
	keys := strings.Fields("WMESH_AP_MODE WMESH_BACKHAUL_FREQ WMESH_BACKHAUL_KEY_FILE WMESH_BACKHAUL_ORPHAN_TAKEOVER WMESH_BACKHAUL_RADIO WMESH_BACKHAUL_SSID WMESH_BACKHAUL_STA_IF WMESH_GPS WMESH_QCA_RSSI_MAGNITUDE")
	if !r.SingleOnly {
		keys = append(keys, strings.Fields("WMESH_BACKHAUL_MLO_FREQS WMESH_BACKHAUL_MLO_RADIOS WMESH_BACKHAUL_MLO_SSID WMESH_BACKHAUL_ROUTE_ADDR WMESH_BACKHAUL_ROUTE_GW WMESH_BACKHAUL_ROUTE_METRIC")...)
	}
	if len(i.Env) != len(keys) {
		return errors.New("unexpected relay environment")
	}
	for _, k := range keys {
		if i.Env[k] == "" {
			return errors.New("missing relay environment setting")
		}
	}
	root, e := netip.ParseAddr(r.RootIP)
	source, e2 := netip.ParseAddr(r.SourceIP)
	if e != nil || e2 != nil || !root.Is4() || !source.Is4() || !root.IsGlobalUnicast() || !source.IsGlobalUnicast() || root == source || i.Env["WMESH_AP_MODE"] != "relay" || i.Env["WMESH_BACKHAUL_STA_IF"] != r.Station {
		return errors.New("invalid measured addresses or registered station")
	}
	if !r.SingleOnly {
		prefix, err := netip.ParsePrefix(i.Env["WMESH_BACKHAUL_ROUTE_ADDR"])
		if err != nil || prefix.Addr() != source || !prefix.Contains(root) || root.String() != i.Env["WMESH_BACKHAUL_ROUTE_GW"] {
			return errors.New("measured path differs from registered MLO/fallback route")
		}
	}
	if r.Marker != "" {
		dir := filepath.Dir(r.Marker)
		st, err := os.Lstat(dir)
		if filepath.Dir(dir) != "/tmp" || filepath.Base(r.Marker) != "parent-owner" || filepath.Clean(r.Marker) != r.Marker || err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != 0 {
			return errors.New("marker requires a root-owned private tmpfs stage")
		}
	}
	return nil
}

func readOnly(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}
func (r *relaySpec) association() (relaySpec, error) {
	current := *r
	data, err := readOnly("wpa_cli", "-p", "/var/run/wpa_supplicant", "-i", r.Station, "status")
	if err != nil {
		return current, errors.New("supplicant status unavailable")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			if _, seen := fields[k]; seen {
				return current, errors.New("ambiguous supplicant status")
			}
			fields[k] = v
		}
	}
	freq, e := strconv.ParseUint(fields["freq"], 10, 16)
	mac, e2 := net.ParseMAC(fields["bssid"])
	if e != nil || e2 != nil || len(mac) != 6 || mac[0]&1 != 0 || fields["wpa_state"] != "COMPLETED" || fields["key_mgmt"] != "SAE" || fields["ssid"] == "" || !regexp.MustCompile("^[0-9]+$").MatchString(fields["id"]) {
		return current, errors.New("active WPA3 station identity unavailable")
	}
	dev, err := net.InterfaceByName(r.Station)
	if err != nil || fields["address"] != dev.HardwareAddr.String() {
		return current, errors.New("kernel station address mismatch")
	}
	link, err := readOnly("iw", "dev", r.Station, "link")
	if err != nil || !strings.HasPrefix(link, "Connected to "+mac.String()+" ") {
		return current, errors.New("kernel association differs")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return current, err
	}
	current.BootID = strings.TrimSpace(string(boot))
	current.Ifindex = dev.Index
	current.Profile = fields["id"]
	current.SSID = fields["ssid"]
	current.BSSID = mac.String()
	current.Frequency = uint16(freq)
	return current, nil
}

func (s spec) verifyMarker() error {
	r := s.Relay
	if r.Marker == "" {
		return nil
	}
	bssid, err := net.ParseMAC(r.BSSID)
	if err != nil {
		return err
	}
	a := backhaul.ParentAssociation{SSID: r.SSID, FrequencyMHz: r.Frequency}
	copy(a.BSSID[:], bssid)
	if err = (backhaul.BackhaulOwnerMarkerProof{Path: r.Marker}).Verify(r.Station, r.Ifindex, r.Profile, a); err != nil {
		return errors.New("owner marker does not match current generation or has expired")
	}
	return nil
}

func (s spec) verifyRelayState(owner int) error {
	r := s.Relay
	current, err := r.association()
	if err != nil || current != *r {
		return errors.New("boot, station generation or association differs from baseline")
	}
	// The real candidate performs nl80211, local-address, bridge, destination
	// and source-bound route checks. No trial can add a route to satisfy them.
	source, err := readOnly(s.private("cameshd"), "parent-capable", "source", "-station-if", r.Station, "-root-ip", r.RootIP)
	if err != nil || source != r.SourceIP {
		return errors.New("source-bound root path changed")
	}
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	for _, p := range procs {
		pid, e := strconv.Atoi(p.Name())
		if e != nil || pid == owner {
			continue
		}
		b, e := os.ReadFile(filepath.Join("/proc", p.Name(), "cmdline"))
		if e != nil {
			continue
		}
		args := strings.Split(string(b), "\x00")
		if len(args) > 3 && args[1] == "agent" && args[2] == "-net" && args[3] == s.Registration.Command[3] {
			return errors.New("second agent process on this mesh")
		}
	}
	return nil
}

func (s spec) preflightRelay() error {
	r := s.Relay
	current, err := r.association()
	if err != nil || current.SSID != s.Registration.Env["WMESH_BACKHAUL_SSID"] {
		return errors.New("registered backhaul is not the associated station")
	}
	*r = current
	if err = s.verifyRelayState(s.OldPID); err != nil {
		return err
	}
	if err = s.verifyMarker(); err != nil {
		return err
	}
	if _, err = readOnly(s.private("cameshd"), "parent-capable", "relay", "-station-if", r.Station, "-source-ip", "", "-root-ip", r.RootIP); err != nil {
		return fmt.Errorf("candidate relay capability rejected: %w", err)
	}
	return nil
}

// Called only by setup's error return. The directory identity was captured at
// creation; once setup succeeds, the caller and watchdog own all recovery files.
func removeRejectedRelayStage(s spec, created os.FileInfo) error {
	if filepath.Dir(s.Base) != "/tmp" || !strings.HasPrefix(filepath.Base(s.Base), "cameshd-parent-controller-trial.") {
		return errors.New("unexpected trial stage path")
	}
	now, err := os.Lstat(s.Base)
	if err != nil || !now.IsDir() || !created.IsDir() || !os.SameFile(now, created) {
		return errors.New("trial stage identity changed")
	}
	if exists(s.private("armed")) || exists(s.private("watchdog.log")) {
		return errors.New("retaining watchdog state")
	}
	files := []string{s.private("plan"), s.private("cameshd"), s.launcher(), s.old(), s.private(""), s.Base}
	for _, path := range files {
		if active, _, err := mounted(path); err != nil || active {
			return errors.New("retaining mounted trial stage")
		}
	}
	for _, path := range files {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
