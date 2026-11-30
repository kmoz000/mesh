//go:build linux

package mloap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
)

var ErrLinuxOwnership = errors.New("mloap: live MLD ownership does not match manifest")

// OwnerManifest is written by the VIF provisioner at controlled creation,
// never inferred from a scan or from a matching interface prefix. It is private
// to root and scoped to one kernel boot.
type OwnerManifest struct {
	// Scope distinguishes a controlled creation receipt from a read-only
	// lease of retained netdevs. Both authorize BSS operations only; neither
	// authorizes netdev deletion through this package.
	Scope              string      `json:"scope,omitempty"`
	BootID             string      `json:"boot_id"`
	MLDInterface       string      `json:"mld_interface"`
	MLDIfIndex         int         `json:"mld_ifindex"`
	MLDAddress         [6]byte     `json:"mld_address"`
	Bridge             string      `json:"bridge"`
	PrivateBridgeIndex int         `json:"private_bridge_ifindex,omitempty"`
	Links              []OwnerLink `json:"links"`
}

type OwnerLink struct {
	Link    Link   `json:"link"`
	IfIndex int    `json:"ifindex"`
	Phy     string `json:"phy"`
}

// LinuxOps performs local readback and hostapd BSS operations. No default
// instance exists; a caller must provide an exact owner manifest and a live
// fallback traffic verifier. The manifest's provisioner remains separate.
type LinuxOps struct {
	ManifestPath string
	// BridgeAttachReceiptPath is a private, same-boot receipt from the
	// independently guarded retained-parent bridge transaction.
	BridgeAttachReceiptPath string
	PrivateBridgeIndex      int
	RunRoot                 string
	SysRoot                 string
	GlobalSocket            string
	Fallback                func() error
	Command                 func(string, ...string) ([]byte, error) // nil uses exec.Command
	reservation             *os.File
	guard                   *localGuard
	stagedDir               string
	manifest                OwnerManifest
}

func (o *LinuxOps) defaults() {
	if o.RunRoot == "" {
		o.RunRoot = "/tmp/run"
	}
	if o.SysRoot == "" {
		o.SysRoot = "/sys/class/net"
	}
	if o.GlobalSocket == "" {
		o.GlobalSocket = "/var/run/hostapd/global"
	}
}

func privateRootFile(path string, max int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 ||
		st.Size() <= 0 || st.Size() > max {
		return nil, ErrLinuxOwnership
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return nil, ErrLinuxOwnership
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrLinuxOwnership
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, ErrLinuxOwnership
	}
	return b, nil
}

func privateRootSocket(path string) error {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return ErrLinuxOwnership
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return ErrLinuxOwnership
	}
	return nil
}

func readValue(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func linkBase(path string) string {
	v, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	return filepath.Base(v)
}

func (o *LinuxOps) command(name string, args ...string) ([]byte, error) {
	if o.Command != nil {
		return o.Command(name, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

var channelLine = regexp.MustCompile(`(?m)^\s*channel ([0-9]+) \([0-9]+ MHz\), width: ([0-9]+) MHz, center1: ([0-9]+) MHz`)
var ehtMACLine = regexp.MustCompile(`^EHT MAC Capabilities \(0x[[:xdigit:]]+\):$`)
var ehtPHYLine = regexp.MustCompile(`^EHT PHY Capabilities: \(0x[[:xdigit:]]+\):$`)

// QSDK iw prints EHT capability records inside the HE Iftypes section.
// Scope both capability records to the same AP-capable section of this band.
func hasEHTAPType(block []byte) bool {
	sectionDepth := -1
	var mac, phy bool
	for _, line := range strings.Split(string(block), "\n") {
		text := strings.TrimLeft(line, " \t")
		if text == "" {
			continue
		}
		depth := len(line) - len(text)
		if depth <= sectionDepth {
			sectionDepth = -1
		}
		kind, types, header := strings.Cut(text, " Iftypes:")
		if header {
			sectionDepth = -1
			mac, phy = false, false
			for _, role := range strings.Split(types, ",") {
				if strings.TrimSpace(role) != "AP" {
					continue
				}
				switch kind {
				case "EHT":
					return true
				case "HE":
					sectionDepth = depth
				}
			}
			continue
		}
		if sectionDepth >= 0 {
			mac = mac || ehtMACLine.MatchString(text)
			phy = phy || ehtPHYLine.MatchString(text)
			if mac && phy {
				return true
			}
		}
	}
	return false
}

var phyBandLine = regexp.MustCompile(`(?m)^\s*Band [0-9]+:`)

func bandHasEHTAP(out []byte, frequencyMHz int) bool {
	starts := phyBandLine.FindAllIndex(out, -1)
	if len(starts) == 0 {
		return false
	}
	freq := regexp.MustCompile(`(?m)^\s*\*\s*` + strconv.Itoa(frequencyMHz) + ` MHz\b[^\n]*`)
	for i, start := range starts {
		end := len(out)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		block := out[start[0]:end]
		frequencyLine := strings.ToLower(string(freq.Find(block)))
		if frequencyLine != "" && !strings.Contains(frequencyLine, "disabled") &&
			!strings.Contains(frequencyLine, "no ir") && !strings.Contains(frequencyLine, "no-ir") &&
			hasEHTAPType(block) {
			return true
		}
	}
	return false
}

func (o *LinuxOps) observedChannel(iface string) (int, int, int, error) {
	out, err := o.command("iw", "dev", iface, "info")
	if err != nil {
		return 0, 0, 0, ErrLinuxOwnership
	}
	m := channelLine.FindSubmatch(out)
	if len(m) != 4 {
		return 0, 0, 0, ErrLinuxOwnership
	}
	ch, e1 := strconv.Atoi(string(m[1]))
	width, e2 := strconv.Atoi(string(m[2]))
	center, e3 := strconv.Atoi(string(m[3]))
	if e1 != nil || e2 != nil || e3 != nil {
		return 0, 0, 0, ErrLinuxOwnership
	}
	return ch, width, center, nil
}

func (o *LinuxOps) readManifest() (OwnerManifest, error) {
	var m OwnerManifest
	if o == nil || o.ManifestPath == "" || o.Fallback == nil || os.Geteuid() != 0 {
		return m, ErrLinuxOwnership
	}
	o.defaults()
	b, err := privateRootFile(o.ManifestPath, 4096)
	if err != nil {
		return m, err
	}
	if json.Unmarshal(b, &m) != nil ||
		(m.Scope != "" && m.Scope != "created" && m.Scope != "retained_bss_only") ||
		!validToken(m.MLDInterface, 15) ||
		!validMAC(m.MLDAddress) || !validToken(m.Bridge, 15) ||
		len(m.Links) < 2 || len(m.Links) > 4 ||
		m.BootID == "" || m.BootID != readValue("/proc/sys/kernel/random/boot_id") {
		return OwnerManifest{}, ErrLinuxOwnership
	}
	if m.MLDIfIndex <= 0 {
		return OwnerManifest{}, ErrLinuxOwnership
	}
	return m, nil
}

func sameLink(a, b Link) bool { return a == b }

func (o *LinuxOps) VerifyOwned(p Profile) error {
	if err := o.verifyInterfaces(p); err != nil {
		return err
	}
	if o.PrivateBridgeIndex != 0 && linkBase(filepath.Join(o.SysRoot, o.manifest.MLDInterface, "master")) != p.Bridge {
		return ErrLinuxOwnership
	}
	if o.manifest.Scope == "retained_bss_only" {
		return verifyBridgeAttachReceipt(o, p, o.manifest.MLDInterface, o.manifest.MLDIfIndex, o.manifest.BootID)
	}
	return nil
}

// A retained bridge lease can expire before teardown. Removal still needs
// exact live interface identities, while adding a BSS needs a live lease.
func (o *LinuxOps) verifyInterfaces(p Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	m, err := o.readManifest()
	if err != nil {
		return err
	}
	if m.PrivateBridgeIndex != o.PrivateBridgeIndex || m.PrivateBridgeIndex != 0 && (m.Scope != "retained_bss_only") {
		return ErrLinuxOwnership
	}
	if m.MLDAddress != p.MLDAddress || m.Bridge != p.Bridge ||
		len(m.Links) != len(p.Links) {
		return ErrLinuxOwnership
	}
	root := o.SysRoot
	parent := filepath.Join(root, m.MLDInterface)
	attached := linkBase(filepath.Join(parent, "master")) == m.Bridge
	if attached && m.PrivateBridgeIndex != 0 {
		attached = readValue(filepath.Join(root, m.Bridge, "ifindex")) == strconv.Itoa(m.PrivateBridgeIndex)
	}
	// The independent bridge guard can detach before BSS rollback. Only
	// removal may proceed on the exact now-detached MLD and owned link VIFs.
	detachedPrivate := m.PrivateBridgeIndex > 0 && noMaster(root, m.MLDInterface)
	if readValue(filepath.Join(parent, "address")) != macString(m.MLDAddress) ||
		readValue(filepath.Join(parent, "ifindex")) != strconv.Itoa(m.MLDIfIndex) ||
		(!attached && !detachedPrivate) {
		return ErrLinuxOwnership
	}
	seen := map[string]bool{}
	for _, expected := range p.Links {
		var owned *OwnerLink
		for i := range m.Links {
			if m.Links[i].Link.Interface == expected.Interface {
				owned = &m.Links[i]
				break
			}
		}
		if owned == nil || seen[expected.Interface] || !sameLink(owned.Link, expected) ||
			owned.IfIndex <= 0 || !validToken(owned.Phy, 15) ||
			!strings.HasPrefix(owned.Phy, "phy") {
			return ErrLinuxOwnership
		}
		seen[expected.Interface] = true
		linkPath := filepath.Join(root, expected.Interface)
		if readValue(filepath.Join(linkPath, "address")) != macString(expected.BSSID) ||
			readValue(filepath.Join(linkPath, "ifindex")) != strconv.Itoa(owned.IfIndex) ||
			linkBase(filepath.Join(linkPath, "master")) != m.MLDInterface ||
			linkBase(filepath.Join(linkPath, "phy80211")) != owned.Phy ||
			linkBase(filepath.Join(root, expected.Radio, "phy80211")) != owned.Phy {
			return ErrLinuxOwnership
		}
		ch, width, center, err := o.observedChannel(expected.Interface)
		if err != nil || ch != expected.Channel || width != expected.WidthMHz ||
			center != linkCenterFrequency(expected) {
			return ErrLinuxOwnership
		}
	}
	o.manifest = m
	return nil
}

// VerifyCapabilities requires evidence that each observed radio exposes EHT
// and all links belong to the same QSDK MLD phy. Unsupported or unreported
// capability is a preflight failure, even if the current channel is valid.
func (o *LinuxOps) VerifyCapabilities(p Profile) error {
	if err := o.VerifyOwned(p); err != nil {
		return err
	}
	var mldPhy string
	for _, l := range p.Links {
		group := readValue(filepath.Join(o.SysRoot, l.Radio, "mldphy_name"))
		if !validToken(group, 32) || (mldPhy != "" && group != mldPhy) {
			return ErrLinuxOwnership
		}
		mldPhy = group
		var phy string
		for _, owned := range o.manifest.Links {
			if owned.Link.Interface == l.Interface {
				phy = owned.Phy
				break
			}
		}
		out, err := o.command("iw", "phy", phy, "info")
		if err != nil || !bandHasEHTAP(out, linkFrequency(l)) {
			return ErrLinuxOwnership
		}
	}
	return nil
}

func (o *LinuxOps) VerifyFallback() error {
	if o == nil || o.Fallback == nil {
		return ErrLinuxOwnership
	}
	return o.Fallback()
}

func (o *LinuxOps) bssSocket(l Link) string {
	return filepath.Join(filepath.Dir(filepath.Dir(o.GlobalSocket)), "hostapd-"+l.Radio, l.Interface)
}

func (o *LinuxOps) VerifyStopped(l Link) error {
	if _, err := os.Lstat(o.bssSocket(l)); err == nil {
		return errors.New("mloap: BSS socket still exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (o *LinuxOps) VerifyBSS(l Link) error {
	if o == nil {
		return ErrLinuxOwnership
	}
	if err := privateRootSocket(o.bssSocket(l)); err != nil {
		return err
	}
	conn, err := hostapd.Open(o.bssSocket(l))
	if err != nil {
		return err
	}
	defer conn.Close()
	reply, err := conn.Request("STATUS", 500*time.Millisecond)
	if err != nil {
		return err
	}
	if exactLines([]byte(reply))["state"] != "ENABLED" {
		return errors.New("mloap: BSS not enabled")
	}
	identity, err := hostapd.ParseAPIdentity(reply, reply, time.Now())
	if err != nil || identity.BSSID != l.BSSID || identity.FrequencyMHz != linkFrequency(l) {
		return errors.New("mloap: BSS identity mismatch")
	}
	// QSDK can keep reporting ENABLED after the member VIF is down.
	if !interfaceAdminStateMatches(filepath.Join(o.SysRoot, l.Interface), true) {
		return errors.New("mloap: BSS member interface is not verified administratively up")
	}
	return nil
}

func linkFrequency(l Link) int {
	if l.Band == "6g" {
		return 5950 + 5*l.Channel
	}
	return 5000 + 5*l.Channel
}

func linkCenterFrequency(l Link) int {
	if l.Band == "6g" {
		return 5950 + 5*l.Center
	}
	return 5000 + 5*l.Center
}

func (o *LinuxOps) globalCommand(cmd string) error {
	if err := privateRootSocket(o.GlobalSocket); err != nil {
		return err
	}
	conn, err := hostapd.Open(o.GlobalSocket)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.RequestOK(cmd, time.Second)
}

func (o *LinuxOps) AddBSS(l Link, configPath string) error {
	if o == nil || o.stagedDir == "" || filepath.Dir(configPath) != o.stagedDir ||
		filepath.Base(configPath) != l.Interface+".conf" {
		return ErrLinuxOwnership
	}
	if err := o.VerifyOwned(Profile{MLDAddress: o.manifest.MLDAddress, Bridge: o.manifest.Bridge, SSID: "placeholder", Links: manifestLinks(o.manifest)}); err != nil {
		return err
	}
	if _, err := privateRootFile(configPath, 4096); err != nil {
		return err
	}
	if o.guard == nil {
		return ErrLinuxOwnership
	}
	lock, err := os.OpenFile(filepath.Join(o.stagedDir, "transition.lock"), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(o.stagedDir, "rolling-back")); !errors.Is(err, os.ErrNotExist) {
		return ErrLinuxOwnership
	}
	if err := o.guard.Verify(); err != nil {
		return err
	}
	if o.PrivateBridgeIndex != 0 {
		if err := o.VerifyFallback(); err != nil {
			return err
		}
	}
	return o.globalCommand("ADD bss_config=" + l.Interface + ":" + configPath)
}

func manifestLinks(m OwnerManifest) []Link {
	out := make([]Link, len(m.Links))
	for i, l := range m.Links {
		out[i] = l.Link
	}
	return out
}

func (o *LinuxOps) RemoveBSS(l Link) error {
	if o == nil || o.stagedDir == "" {
		return ErrLinuxOwnership
	}
	if err := o.verifyInterfaces(Profile{MLDAddress: o.manifest.MLDAddress, Bridge: o.manifest.Bridge,
		SSID: "placeholder", Links: manifestLinks(o.manifest)}); err != nil {
		return err
	}
	if _, err := os.Lstat(o.bssSocket(l)); errors.Is(err, os.ErrNotExist) {
		// A previous ADD can be queued at the global socket after its
		// caller timed out. Confirm hostapd has drained earlier requests.
		if err := privateRootSocket(o.GlobalSocket); err != nil {
			return err
		}
		conn, err := hostapd.Open(o.GlobalSocket)
		if err != nil {
			return err
		}
		reply, err := conn.Request("PING", time.Second)
		conn.Close()
		if err != nil || strings.TrimSpace(reply) != "PONG" {
			return ErrLinuxOwnership
		}
		if _, err := os.Lstat(o.bssSocket(l)); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	return o.globalCommand("REMOVE " + l.Interface)
}

func (o *LinuxOps) StagePrivate(configs map[string]string) (map[string]string, error) {
	if o == nil || os.Geteuid() != 0 || o.stagedDir != "" {
		return nil, ErrLinuxOwnership
	}
	o.defaults()
	if !filepath.IsAbs(o.RunRoot) {
		return nil, ErrLinuxOwnership
	}
	dir, err := os.MkdirTemp(o.RunRoot, "wmeshd-mlo-ap-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	// All MLO trials on this router share a reservation. Its open file
	// description is inherited by the detached rollback watcher.
	reservation, err := os.OpenFile(filepath.Join(o.RunRoot, ".cameshd-mlo-trial.lock"),
		os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	info, err := reservation.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 ||
		info.Sys().(*syscall.Stat_t).Uid != 0 {
		reservation.Close()
		_ = os.Remove(dir)
		return nil, ErrLinuxOwnership
	}
	if err := syscall.Flock(int(reservation.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		reservation.Close()
		_ = os.Remove(dir)
		return nil, fmt.Errorf("mloap: another trial has reserved the BSSes: %w", err)
	}
	o.reservation = reservation
	o.stagedDir = dir
	out := make(map[string]string, len(configs))
	for name, config := range configs {
		if !validToken(name, 15) {
			return out, ErrLinuxOwnership
		}
		path := filepath.Join(dir, name+".conf")
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			return out, err
		}
		out[name] = path
	}
	return out, nil
}

func (o *LinuxOps) CleanStage(paths map[string]string) error {
	if o == nil || o.stagedDir == "" {
		return ErrLinuxOwnership
	}
	for name, path := range paths {
		if !validToken(name, 15) || path != filepath.Join(o.stagedDir, name+".conf") {
			return ErrLinuxOwnership
		}
	}
	if _, err := os.Lstat(filepath.Join(o.stagedDir, "active")); err == nil {
		return errors.New("mloap: rollback still armed")
	}
	if err := os.RemoveAll(o.stagedDir); err != nil {
		return err
	}
	o.stagedDir = ""
	o.guard = nil
	if o.reservation != nil {
		err := o.reservation.Close()
		o.reservation = nil
		return err
	}
	return nil
}

var _ Ops = (*LinuxOps)(nil)

func (o *LinuxOps) String() string {
	return fmt.Sprintf("mloap LinuxOps(manifest=%s)", o.ManifestPath)
}
