//go:build linux

package backhaul

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
)

// interfaceTool creates multi-link interfaces. Affiliating a link vdev with a
// multi-link device takes a vendor attribute that only the platform's own iw
// knows, so this one step is handed to it; everything else stays in-process.
const interfaceTool = "iw"

// MLO is a formed (or forming) multi-link backhaul station.
//
// Three properties of the reference platform (QSDK 12, IPQ9574) shape it:
// the multi-link device must never be deleted (the kernel dereferences a freed
// bond and the unit reboots), so Teardown removes only the links and a later
// Form reuses the device; a link vdev must not be created on a radio that
// already carries another station vdev; and a multi-link station that has
// fallen to DISCONNECTED does not start again on RECONNECT, only on being
// removed from and re-added to the supplicant.
type MLO struct {
	cfg MLOConfig
	g   *hostapd.Conn

	stateMu    sync.Mutex
	statusConn *hostapd.Conn // readback only; retired on any ambiguous reply
}

// MLDPhyForRadios returns the QSDK MLD group shared by all requested radios.
// A standalone EHT radio may have an empty mldphy_name even when another
// radio exposes an MLD wiphy on the same device.
func MLDPhyForRadios(radios []string) (string, error) {
	return sharedMLDPhy("/sys/class", radios)
}

func sharedMLDPhy(sysClass string, radios []string) (string, error) {
	if len(radios) < 2 {
		return "", errors.New("multi-link requires at least two physical radios")
	}
	group := ""
	seen := make(map[string]bool, len(radios))
	for _, radio := range radios {
		if !fs.ValidPath(radio) || radio == "." || strings.Contains(radio, "/") || len(radio) > 15 {
			return "", fmt.Errorf("invalid radio name %q", radio)
		}
		base := filepath.Join(sysClass, "net", radio)
		value, err := os.ReadFile(filepath.Join(base, "mldphy_name"))
		if err != nil {
			return "", fmt.Errorf("read MLD membership for %s: %w", radio, err)
		}
		name := strings.TrimSpace(string(value))
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "/") || (group != "" && group != name) {
			return "", fmt.Errorf("radio %s does not belong to a common MLD group", radio)
		}
		physical, err := os.ReadFile(filepath.Join(base, "phy80211", "name"))
		if err != nil {
			return "", err
		}
		phy := strings.TrimSpace(string(physical))
		if phy == "" || seen[phy] {
			return "", fmt.Errorf("radio %s does not identify a distinct wiphy", radio)
		}
		seen[phy] = true
		group = name
	}
	if info, err := os.Stat(filepath.Join(sysClass, "ieee80211", group)); err != nil || !info.IsDir() {
		return "", fmt.Errorf("MLD wiphy %s is unavailable", group)
	}
	return group, nil
}

// PhyNameOf resolves a radio netdev (e.g. "wifi2") to its wiphy name.
func PhyNameOf(radioNetdev string) (string, error) {
	b, err := os.ReadFile("/sys/class/net/" + radioNetdev + "/phy80211/name")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func netdevExists(name string) bool {
	_, err := os.Stat("/sys/class/net/" + name)
	return err == nil
}

// FormMLO creates what is missing (device, links), hands the links to the
// running supplicant and waits for the association. On failure the links are
// removed again; the multi-link device stays.
func FormMLO(cfg MLOConfig, timeout time.Duration) (*MLO, error) {
	cfg = cfg.withDefaults()
	if cfg.MLDPhyName == "" || cfg.MLDIfName == "" || len(cfg.Links) < 2 || cfg.SSID == "" || cfg.SAEPassword == "" {
		return nil, errors.New("backhaul: multi-link needs a device, two or more links, an SSID and a password")
	}
	tool := findTool(interfaceTool)
	if tool == "" {
		return nil, errors.New("backhaul: multi-link needs the platform's iw")
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	m := &MLO{cfg: cfg}
	ok := false
	defer func() {
		if !ok {
			m.Teardown()
		}
	}()
	if !netdevExists(cfg.MLDIfName) {
		if err := runTool(tool, "phy", cfg.MLDPhyName, "interface", "add", cfg.MLDIfName, "type", "managed"); err != nil {
			return nil, fmt.Errorf("backhaul: create multi-link device %s: %w", cfg.MLDIfName, err)
		}
	}
	if err := nl80211.SetInterfaceUp(cfg.MLDIfName); err != nil {
		return nil, fmt.Errorf("backhaul: bring %s up: %w", cfg.MLDIfName, err)
	}
	for _, l := range cfg.Links {
		if !netdevExists(l.IfName) {
			if err := runTool(tool, "phy", l.PhyName, "interface", "add", l.IfName, "type", "managed", "mld_iface", cfg.MLDIfName); err != nil {
				return nil, fmt.Errorf("backhaul: create link %s on %s: %w", l.IfName, l.PhyName, err)
			}
		}
		if err := nl80211.SetInterfaceUp(l.IfName); err != nil {
			return nil, fmt.Errorf("backhaul: bring %s up: %w", l.IfName, err)
		}
	}
	g, err := hostapd.Open(cfg.GlobalCtrl)
	if err != nil {
		return nil, fmt.Errorf("backhaul: open global supplicant %s: %w", cfg.GlobalCtrl, err)
	}
	m.g = g
	if err := m.join(); err != nil {
		return nil, err
	}
	if err := m.wait(timeout); err != nil {
		return nil, err
	}
	ok = true
	return m, nil
}

// join (re)adds every link to the supplicant from a freshly written file.
func (m *MLO) join() error {
	addr, err := os.ReadFile("/sys/class/net/" + m.cfg.MLDIfName + "/address")
	if err != nil {
		return fmt.Errorf("backhaul: read %s address: %w", m.cfg.MLDIfName, err)
	}
	mldAddr := strings.TrimSpace(string(addr))
	for _, l := range m.cfg.Links {
		_, _ = m.g.Request("INTERFACE_REMOVE "+l.IfName, 3*time.Second)
	}
	for _, l := range m.cfg.Links {
		path := "/var/run/wmeshd-" + l.IfName + ".conf"
		if err := os.WriteFile(path, []byte(mloLinkConf(m.cfg, l, mldAddr)), 0o600); err != nil {
			return fmt.Errorf("backhaul: write %s: %w", path, err)
		}
		err := m.g.RequestOK(interfaceAddFileCmd(l.IfName, path, m.cfg.CtrlDir), 5*time.Second)
		_ = os.Remove(path) // the supplicant has read it; the password does not stay on disk
		if err != nil {
			return fmt.Errorf("backhaul: INTERFACE_ADD %s: %w", l.IfName, err)
		}
	}
	return nil
}

// Rejoin removes the links from the supplicant and adds them again, which is
// the only thing that restarts a multi-link station that has given up. The
// vdevs are untouched.
func (m *MLO) Rejoin(timeout time.Duration) error {
	if m == nil || m.g == nil {
		return errors.New("backhaul: multi-link is detached")
	}
	if err := m.join(); err != nil {
		return err
	}
	return m.wait(timeout)
}

func (m *MLO) wait(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if st, err := m.State(); err == nil && st.Primary != "" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("backhaul: %s did not associate within %s", m.cfg.MLDIfName, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// State reads every link's supplicant status. A missing partner must not hide
// a surviving completed link: that would make the manager tear down a working
// MLO association and select the single-link fallback. If no completed link
// remains, return the first query error for the normal recovery path.
func (m *MLO) State() (MLOState, error) {
	return m.readState(2 * time.Second)
}

func (m *MLO) readState(timeout time.Duration) (MLOState, error) {
	if m == nil {
		return MLOState{}, errors.New("backhaul: multi-link is detached")
	}
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	if m.g == nil {
		return MLOState{}, errors.New("backhaul: multi-link is detached")
	}
	status := map[string]string{}
	var firstErr error
	for _, l := range m.cfg.Links {
		if m.statusConn == nil {
			c, err := hostapd.Open(m.g.Path())
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("backhaul: open status socket for %s: %w", l.IfName, err)
				}
				continue
			}
			m.statusConn = c
		}
		s, err := m.statusConn.Request("IFNAME="+l.IfName+" STATUS", timeout)
		if err != nil {
			// Global control replies have no request or interface tag. A late
			// reply must never become another link's status or a join reply.
			m.statusConn.Close()
			m.statusConn = nil
			if firstErr == nil {
				firstErr = fmt.Errorf("backhaul: status %s: %w", l.IfName, err)
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(s), "FAIL") {
			if firstErr == nil {
				firstErr = fmt.Errorf("backhaul: supplicant does not manage %s", l.IfName)
			}
			continue
		}
		status[l.IfName] = s
	}
	st := mloState(m.cfg, status)
	if st.Primary != "" {
		return st, nil
	}
	return st, firstErr
}

// KeepAwake turns power save off on every link (see Link.KeepAwake).
func (m *MLO) KeepAwake() error {
	var first error
	for _, l := range m.cfg.Links {
		if err := (&Link{cfg: Config{IfName: l.IfName}}).KeepAwake(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// PeerSignal reads one link's access point metrics by MAC.
func (m *MLO) PeerSignal(link, bssid string) (nlwifi.Station, bool, error) {
	mac, ok := parseMAC(bssid)
	if !ok {
		return nlwifi.Station{}, false, errors.New("backhaul: no valid peer BSSID to query")
	}
	ifindex, err := nlwifi.IfIndex(link)
	if err != nil {
		return nlwifi.Station{}, false, err
	}
	return nlwifi.GetStation(ifindex, mac)
}

// IfName returns the multi-link device, the interface that carries traffic.
func (m *MLO) IfName() string { return m.cfg.MLDIfName }

// AttachMLO connects to surviving links without changing them. A missing
// partner vdev does not invalidate an associated link on the shared MLD.
func AttachMLO(cfg MLOConfig) (*MLO, error) {
	cfg = cfg.withDefaults()
	found := false
	for _, l := range cfg.Links {
		if netdevExists(l.IfName) {
			found = true
		}
	}
	if !found {
		return nil, errors.New("backhaul: no multi-link vdev exists")
	}
	g, err := hostapd.Open(cfg.GlobalCtrl)
	if err != nil {
		return nil, fmt.Errorf("backhaul: open global supplicant %s: %w", cfg.GlobalCtrl, err)
	}
	return &MLO{cfg: cfg, g: g}, nil
}

// Detach closes the control connection without changing the links.
func (m *MLO) Detach() {
	if m == nil {
		return
	}
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	if m.statusConn != nil {
		m.statusConn.Close()
		m.statusConn = nil
	}
	if m.g != nil {
		m.g.Close()
		m.g = nil
	}
}

// RemoveMLOLinks takes down whatever links of cfg exist, for a caller that
// holds no MLO (a failed adoption, a daemon that starts in single-link mode).
func RemoveMLOLinks(cfg MLOConfig) error {
	return (&MLO{cfg: cfg.withDefaults()}).Teardown()
}

// Teardown removes the links from the supplicant and deletes their vdevs, so
// the radios are free for a single-link station. The multi-link device is
// left in place on purpose (see MLO).
func (m *MLO) Teardown() error {
	var first error
	if m.g == nil {
		if g, err := hostapd.Open(m.cfg.GlobalCtrl); err == nil {
			m.g = g
		}
	}
	for _, l := range m.cfg.Links {
		if m.g != nil {
			_, _ = m.g.Request("INTERFACE_REMOVE "+l.IfName, 3*time.Second)
		}
		if err := delVdevByName(l.IfName); err != nil && first == nil {
			first = err
		}
	}
	m.Detach()
	return first
}
