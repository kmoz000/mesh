//go:build linux

// Package backhaul forms the daemon's wireless STA link with nl80211 and a
// supplicant control socket. Opt-in QSDK Multi-AP stations also require
// vendor VIF role configuration. The core path was proven on the target
// (research/BACKHAUL-FORMATION.md): create a managed (station) vdev via
// NL80211_CMD_NEW_INTERFACE, hand it to the already-running global
// wpa_supplicant with INTERFACE_ADD, configure a WPA3-SAE network over the
// control socket, and confirm association. The SAE password is the
// network-derived backhaul key (wmproto.BackhaulPSK); both ends compute it, so
// there is no provisioning/DPP/WPS.
//
// Telemetry for the formed link is read back through internal/nlwifi's by-MAC
// GET_STATION (the QCA AP-vap dump is empty; the doit-by-MAC query works).
package backhaul

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
)

// Link is a formed (or forming) backhaul STA link. It keeps the global-socket
// connection and the interface name so the link can be queried and torn down.
type Link struct {
	cfg       Config
	ifindex   int
	netID     string
	ifpfx     string     // "IFNAME=<if> " — routes a command to the iface over the global socket
	mu        sync.Mutex // serializes control requests with Detach/Teardown
	g         *hostapd.Conn
	retryPath string // pending reconnect after an ambiguous control request
}

var errDetached = errors.New("backhaul: link is detached")

func (l *Link) request(cmd string, timeout time.Duration) (string, error) {
	if l == nil {
		return "", errDetached
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.requestLocked(cmd, timeout)
}

func (l *Link) requestLocked(cmd string, timeout time.Duration) (string, error) {
	if l.g == nil {
		if l.retryPath == "" {
			return "", errDetached
		}
		g, err := hostapd.Open(l.retryPath)
		if err != nil {
			return "", err
		}
		l.g, l.retryPath = g, ""
	}
	reply, err := l.g.Request(cmd, timeout)
	if err != nil {
		// Supplicant datagrams have no request IDs. Abandon this local
		// address so a late reply cannot acknowledge a different command.
		// The original command may have succeeded and must not be replayed.
		l.retryPath = l.g.Path()
		l.g.Close()
		l.g = nil
	}
	return reply, err
}

func (l *Link) requestOK(cmd string, timeout time.Duration) error {
	reply, err := l.request(cmd, timeout)
	if err != nil {
		return err
	}
	if strings.TrimSpace(reply) != "OK" {
		return fmt.Errorf("%w: command not acknowledged", hostapd.ErrRequest)
	}
	return nil
}

func (l *Link) attached() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.g != nil || l.retryPath != ""
}

// Form creates the vdev, adopts it into the running global supplicant, applies
// the SAE network and waits up to timeout for association. On any failure it
// rolls back what it created (network, interface adoption, vdev).
func Form(cfg Config, timeout time.Duration) (_ *Link, formErr error) {
	cfg = cfg.withDefaults()
	if cfg.IfName == "" || cfg.SSID == "" || cfg.SAEPassword == "" {
		return nil, errors.New("backhaul: IfName, SSID and SAEPassword are required")
	}
	if cfg.MultiAPBackhaul && !cfg.FourAddr {
		return nil, errors.New("backhaul: Multi-AP backhaul requires 4addr")
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	// 1. A normal WDS station outlives its netlink socket. Keep its actual
	// creation receipt through setup; never substitute a new occupant of
	// the configured name if bring-up or supplicant configuration fails.
	l := &Link{cfg: cfg, ifpfx: "IFNAME=" + cfg.IfName + " "}
	var created nl80211.Interface
	var registrationAdded bool
	var err error
	if cfg.FourAddr {
		l.g, err = hostapd.Open(cfg.GlobalCtrl)
		if err != nil {
			return nil, fmt.Errorf("backhaul: open global supplicant: %w", err)
		}
		registered, err := mloRegistered(l.g.Request, cfg.IfName)
		if err != nil || registered {
			l.Detach()
			return nil, fmt.Errorf("backhaul: WDS supplicant slot %s unavailable", cfg.IfName)
		}
		created, err = nl80211.NewPersistentFourAddrStation(cfg.Phy, cfg.IfName)
		if err != nil {
			l.Detach()
			return nil, fmt.Errorf("backhaul: create WDS station %s: %w", cfg.IfName, err)
		}
		l.ifindex = created.Ifindex
		if err := nl80211.SetCreatedStationUp(created); err != nil {
			l.Detach()
			return nil, errors.Join(err, nl80211.RemoveIdleCreatedStation(created, true))
		}
	} else {
		if err := createVdev(cfg.Phy, cfg.IfName); err != nil {
			return nil, err
		}
	}
	ok := false
	defer func() {
		if !ok {
			if created.Ifindex > 0 {
				formErr = errors.Join(formErr, l.rollbackCreatedWDS(created, registrationAdded))
			} else {
				l.Teardown()
			}
		}
	}()
	if cfg.FourAddr {
		current, err := nl80211.ReadCreatedStation(created)
		if err != nil {
			return nil, err
		}
		if !current.HaveFourAddr || current.InvalidFourAddr || !current.FourAddr {
			return nil, errors.New("backhaul: WDS station lost four-address mode on bring-up")
		}
	} else {
		l.ifindex, err = nlwifi.IfIndex(cfg.IfName)
		if err != nil {
			return nil, fmt.Errorf("backhaul: resolve ifindex %s: %w", cfg.IfName, err)
		}
	}

	// Apply QSDK's native Multi-AP role only to the STA just created by
	// this transaction. Other nl80211 drivers use the standard profile.
	qsdkMesh := ""
	if cfg.MultiAPBackhaul {
		qsdkMesh = findTool("cfg80211tool_mesh")
		if qsdkMesh != "" {
			if err := ConfigureQSDKMultiAPStation(cfg.IfName); err != nil {
				return nil, err
			}
		}
	}

	// 2. Adopt the vdev into the running global supplicant.
	if l.g == nil {
		l.g, err = hostapd.Open(cfg.GlobalCtrl)
		if err != nil {
			return nil, fmt.Errorf("backhaul: open global supplicant %s: %w", cfg.GlobalCtrl, err)
		}
	}
	if err := l.requestOK(interfaceAddCmd(cfg.IfName, cfg.CtrlDir), 3*time.Second); err != nil {
		// Existing three-address deployments can find the interface already
		// adopted. A fresh WDS formation requires an explicit successful ADD.
		if cfg.FourAddr {
			return nil, fmt.Errorf("backhaul: INTERFACE_ADD %s: %w", cfg.IfName, err)
		}
		if _, serr := l.Observe(); serr != nil {
			return nil, fmt.Errorf("backhaul: INTERFACE_ADD %s: %w", cfg.IfName, err)
		}
	} else {
		registrationAdded = true
	}

	// 3. Configure the SAE network over the interface (via the global socket).
	if qsdkMesh != "" {
		if err := l.requestOK(l.ifpfx+"SET sae_pwe 1", 2*time.Second); err != nil {
			return nil, fmt.Errorf("backhaul: enable H2E on owned Multi-AP station: %w", err)
		}
		pwe, err := l.request(l.ifpfx+"GET sae_pwe", 2*time.Second)
		if err != nil || strings.TrimSpace(pwe) != "1" {
			return nil, errors.New("backhaul: owned Multi-AP station did not confirm H2E")
		}
	} else {
		_ = l.requestOK(l.ifpfx+"SET sae_pwe 2", 2*time.Second)
	}
	reply, err := l.request(l.ifpfx+"ADD_NETWORK", 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("backhaul: ADD_NETWORK: %w", err)
	}
	netID := netIDFromReply(reply)
	if netID == "" {
		return nil, fmt.Errorf("backhaul: ADD_NETWORK gave no id: %q", strings.TrimSpace(reply))
	}
	l.netID = netID
	for _, cmd := range netCommands(cfg, netID) {
		if err := l.requestOK(l.ifpfx+cmd, 2*time.Second); err != nil {
			return nil, fmt.Errorf("backhaul: configure owned supplicant network: %w", err)
		}
	}

	// 4. Wait for association.
	if err := l.waitAssociated(timeout); err != nil {
		return nil, err
	}
	ok = true
	return l, nil
}

// waitAssociated polls STATUS until wpa_state=COMPLETED or the deadline.
func (l *Link) waitAssociated(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		st, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
		if err == nil && statusComplete(st) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("backhaul: %s did not associate within %s", l.cfg.IfName, timeout)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// Associated reports whether the link is currently associated (COMPLETED).
func (l *Link) Associated() (bool, error) {
	if l == nil {
		return false, errDetached
	}
	st, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return false, err
	}
	return statusComplete(st), nil
}

// Matches reports whether the live supplicant association belongs to the
// configured backhaul. It is safe for observing an interface created by the
// platform: it performs STATUS only and never alters or removes the vdev.
func (l *Link) Matches() (bool, error) {
	if l == nil {
		return false, errDetached
	}
	st, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return false, err
	}
	return statusMatches(l.cfg, st), nil
}

// Observe reads the current supplicant state without modifying the interface.
// An unrecognized state is an error so callers cannot mistake it for an idle
// orphan and remove a live platform interface.
func (l *Link) Observe() (LinkStatus, error) {
	if l == nil {
		return LinkStatus{}, errDetached
	}
	st, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return LinkStatus{}, err
	}
	return observeStatus(l.cfg, st)
}

// CarrierAfterStatusError checks the identity and carrier of the original
// station when the supplicant cannot answer. A reused name belongs to a
// different netdev and must be detached from the manager without teardown.
func (l *Link) CarrierAfterStatusError() (gone, down bool) {
	if l == nil || l.ifindex <= 0 {
		return false, false
	}
	carrier, err := os.ReadFile("/sys/class/net/" + l.cfg.IfName + "/carrier")
	idx, idxErr := nlwifi.IfIndex(l.cfg.IfName)
	if os.IsNotExist(idxErr) || (idxErr == nil && idx != l.ifindex) {
		return true, false
	}
	return false, idxErr == nil && err == nil && strings.TrimSpace(string(carrier)) == "0"
}

// Reconnecting reports whether the supplicant is itself working to bring the
// configured network back (scanning, authenticating, associating or in the key
// handshake). After a deauthentication or a brief loss of the AP it normally
// recovers within seconds, which is faster than removing and re-creating the
// interface. An error means the supplicant or the interface is gone.
func (l *Link) Reconnecting() (bool, error) {
	if l == nil {
		return false, errDetached
	}
	st, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return false, err
	}
	return statusReconnecting(st), nil
}

// Scan asks the supplicant to scan the given frequencies (the whole band when
// none are given) without changing the association.
func (l *Link) Scan(freqsMHz []int) error {
	if l == nil {
		return errDetached
	}
	cmd := "SCAN"
	for i, f := range freqsMHz {
		if i == 0 {
			cmd += " freq="
		} else {
			cmd += ","
		}
		cmd += strconv.Itoa(f)
	}
	return l.requestOK(l.ifpfx+cmd, 2*time.Second)
}

// ParentScanShared reports whether another virtual interface uses this
// station's PHY. A missing/replaced station makes the topology indeterminate.
func (l *Link) ParentScanShared() (bool, error) {
	if l == nil {
		return false, ErrParentTrialInvalid
	}
	interfaces, err := nl80211.Interfaces()
	if err != nil {
		return false, err
	}
	own, shared := false, false
	for _, iface := range interfaces {
		if iface.Wiphy != l.cfg.Phy {
			continue
		}
		if iface.Ifindex == l.ifindex && iface.Name == l.cfg.IfName && iface.Type == nl80211.InterfaceTypeStation {
			own = true
		} else {
			shared = true
		}
	}
	if !own {
		return false, ErrParentTrialInvalid
	}
	return shared, nil
}

// ScanParentChannel requests one passive scan, with no network selection.
// A co-located AP may only be scanned on its present channel.
func (l *Link) ScanParentChannel(frequency int) error {
	if l == nil || frequency < 2400 || frequency > 7125 {
		return ErrParentTrialInvalid
	}
	if err := CheckAPChannel(l.cfg.Phy, frequency); err != nil {
		return err
	}
	return l.requestOK(l.ifpfx+"SCAN TYPE=ONLY passive=1 freq="+strconv.Itoa(frequency), 2*time.Second)
}

// SeesFresh reports whether the last scan contains a recently observed BSS
// for this SSID on a configured frequency. SCAN_RESULTS alone can retain an
// old BSS after its AP stops, which must never tear down a working fallback.
func (l *Link) SeesFresh(ssid string, freqsMHz []int, maxAgeSeconds int) (bool, error) {
	if l == nil {
		return false, errDetached
	}
	res, err := l.request(l.ifpfx+"SCAN_RESULTS", 3*time.Second)
	if err != nil {
		return false, err
	}
	for _, row := range scanResultRows(res, ssid, freqsMHz) {
		bss, err := l.request(l.ifpfx+"BSS "+row.bssid, 500*time.Millisecond)
		if err != nil {
			continue
		}
		if bssFresh(bss, row, ssid, maxAgeSeconds) {
			return true, nil
		}
	}
	return false, nil
}

// CachedCandidates observes unassociated BSS entries already in the
// supplicant cache. It sends STATUS, SCAN_RESULTS and bounded BSS reads only;
// it never issues SCAN, ROAM, SET_NETWORK or any radio-changing command.
// A caller must separately verify BSSID ownership, PMF and forwarding before
// treating an observation as an eligible mesh parent.
func (l *Link) CachedCandidates(ssid string, maxAge time.Duration) ([]Candidate, error) {
	if l == nil {
		return nil, errDetached
	}
	if ssid == "" || maxAge <= 0 || maxAge > 30*time.Second {
		return nil, fmt.Errorf("backhaul: candidate cache age must be within 30 seconds")
	}
	status, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return nil, err
	}
	var current [6]byte
	if statusComplete(status) {
		current, _ = parseMAC(statusField(status, "bssid"))
	}
	results, err := l.request(l.ifpfx+"SCAN_RESULTS", 3*time.Second)
	if err != nil {
		return nil, err
	}
	rows := candidateRows(results, ssid, MaxCachedCandidates)
	now := time.Now()
	out := make([]Candidate, 0, len(rows))
	for _, row := range rows {
		if row.bssid == current {
			continue
		}
		detail, err := l.request(l.ifpfx+"BSS "+formatCandidateMAC(row.bssid), 500*time.Millisecond)
		if err != nil {
			return nil, err
		}
		if c, ok := candidateFromDetail(row, detail, now, maxAge); ok {
			out = append(out, c)
		}
	}
	sortCandidates(out)
	return out, nil
}

// vendorPowerSaveTool is the QSDK utility that sets a QCA interface's own
// power-save mode. On that driver the standard nl80211 switch reads "off"
// while the vendor mode still dozes the station.
const vendorPowerSaveTool = "cfg80211tool"

// KeepAwake turns power save off on the backhaul station, by the standard
// nl80211 command and, where the platform has it, by the vendor's own tool.
// A dozing backhaul station makes its access point hold every frame for it
// until the next beacon: on the reference device that turned a 2 ms hop into
// one that swung between 2 and 115 ms. It is best effort and returns the
// first error only for logging; a driver without power save has nothing to do.
func (l *Link) KeepAwake() error {
	if l == nil {
		return errors.New("backhaul: link is detached")
	}
	var first error
	if ifindex, err := nlwifi.IfIndex(l.cfg.IfName); err != nil {
		first = err
	} else if err := nl80211.SetPowerSave(ifindex, false); err != nil {
		first = err
	}
	if tool := findTool(vendorPowerSaveTool); tool != "" {
		if err := runTool(tool, l.cfg.IfName, "powersave", "0"); err != nil && first == nil {
			first = err
		} else if err == nil {
			first = nil
		}
	}
	return first
}

// runTool runs a platform utility with a usable PATH. Some are shell scripts
// shipped without an interpreter line, which the kernel refuses to execute
// directly; those are handed to the shell, as an interactive shell would.
func runTool(tool string, args ...string) error {
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd := exec.Command(tool, args...)
	cmd.Env = env
	err := cmd.Run()
	if errors.Is(err, syscall.ENOEXEC) {
		cmd = exec.Command("/bin/sh", append([]string{tool}, args...)...)
		cmd.Env = env
		err = cmd.Run()
	}
	return err
}

// findTool locates a platform utility. A service manager may start the daemon
// with an empty PATH, so the usual system directories are tried as well.
func findTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
		if st, err := os.Stat(dir + "/" + name); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return dir + "/" + name
		}
	}
	return ""
}

// PeerBSSID returns the currently-associated AP BSSID, from STATUS, or "".
func (l *Link) PeerBSSID() string {
	if l == nil {
		return ""
	}
	st, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil {
		return ""
	}
	return statusField(st, "bssid")
}

// PeerSignal reads the backhaul AP's measured metrics from the STA side via
// nl80211 GET_STATION by MAC. ok is false when the peer is not (yet) associated.
func (l *Link) PeerSignal() (nlwifi.Station, bool, error) {
	bssid := l.cfg.BSSID
	if bssid == "" {
		bssid = l.PeerBSSID()
	}
	mac, mok := parseMAC(bssid)
	if !mok {
		return nlwifi.Station{}, false, errors.New("backhaul: no valid peer BSSID to query")
	}
	return nlwifi.GetStation(l.ifindex, mac)
}

// IfName returns the interface name of the link.
func (l *Link) IfName() string { return l.cfg.IfName }

// Attach connects to an already-formed link's running supplicant for status or
// teardown, without creating or reconfiguring anything; the interface must exist.
func Attach(cfg Config) (*Link, error) {
	cfg = cfg.withDefaults()
	if cfg.IfName == "" {
		return nil, errors.New("backhaul: IfName is required")
	}
	g, err := hostapd.Open(cfg.GlobalCtrl)
	if err != nil {
		return nil, fmt.Errorf("backhaul: open global supplicant %s: %w", cfg.GlobalCtrl, err)
	}
	l := &Link{cfg: cfg, ifpfx: "IFNAME=" + cfg.IfName + " ", g: g}
	if ix, ierr := nlwifi.IfIndex(cfg.IfName); ierr == nil {
		l.ifindex = ix
	}
	return l, nil
}

// Detach closes the control connection without changing the link.
func (l *Link) Detach() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.retryPath = ""
	if l.g != nil {
		l.g.Close()
		l.g = nil
	}
}

// Teardown removes the network, de-adopts the interface from the global
// supplicant and deletes the vdev. It is safe to call on a partially-formed
// link (each step is best-effort) and closes the control connection.
func (l *Link) Teardown() error {
	if l == nil {
		return errDetached
	}
	var first error
	note := func(e error) {
		if e != nil && first == nil {
			first = e
		}
	}
	l.mu.Lock()
	if l.g != nil || l.retryPath != "" {
		// Remove any configured networks on the interface, then de-adopt it from
		// the global supplicant. "all" covers both a link we formed (known netID)
		// and one we merely Attach-ed to. Results are best-effort: the interface
		// or networks may already be gone.
		_, _ = l.requestLocked(l.ifpfx+"REMOVE_NETWORK all", 2*time.Second)
		_, _ = l.requestLocked("INTERFACE_REMOVE "+l.cfg.IfName, 2*time.Second)
		if l.g != nil {
			l.g.Close()
			l.g = nil
		}
		l.retryPath = ""
	}
	l.mu.Unlock()
	if err := delVdevByName(l.cfg.IfName); err != nil {
		note(err)
	}
	return first
}

// --- standard nl80211 operations ---

func createVdev(phy int, ifname string) error {
	if err := nl80211.NewStationInterface(phy, ifname, false); err != nil {
		return fmt.Errorf("backhaul: create vdev %q on phy%d: %w", ifname, phy, err)
	}
	if err := nl80211.SetInterfaceUp(ifname); err != nil {
		return fmt.Errorf("backhaul: bring %q up: %w", ifname, err)
	}
	return nil
}

func delVdevByName(ifname string) error {
	ifindex, err := nlwifi.IfIndex(ifname)
	if err != nil {
		return nil // already gone
	}
	if err := nl80211.DeleteInterface(ifindex); err != nil {
		return fmt.Errorf("backhaul: delete vdev %q (ifindex %d): %w", ifname, ifindex, err)
	}
	return nil
}

// PhyIndexOf resolves a radio netdev name (e.g. "wifi2") to its wiphy index via
// sysfs, the value NL80211_ATTR_WIPHY wants for interface creation.
func PhyIndexOf(radioNetdev string) (int, error) {
	b, err := os.ReadFile("/sys/class/net/" + radioNetdev + "/phy80211/index")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}
