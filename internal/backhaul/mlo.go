//go:build linux

package backhaul

import (
	"crypto/rand"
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
	cfg     MLOConfig
	g       *hostapd.Conn
	members map[string]mloMemberReceipt // kernel identities observed at creation or attachment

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

// FormMLO forms fresh members, reusing an empty MLD. Existing member vdevs
// belong on the observational AttachMLO path. The MLD is never deleted.
func FormMLO(cfg MLOConfig, timeout time.Duration) (_ *MLO, formErr error) {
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
	g, err := hostapd.Open(cfg.GlobalCtrl)
	if err != nil {
		return nil, fmt.Errorf("backhaul: open global supplicant: %w", err)
	}
	m := &MLO{cfg: cfg, g: g}
	var created []mloMemberReceipt
	token := "cameshd-mlo-" + rand.Text()
	current := func(link MLOLinkConfig) (mloMemberReceipt, error) { return readMLOMember(cfg.MLDIfName, link) }
	defer func() {
		if formErr != nil {
			// A late ADD reply must not be consumed as an inventory reply.
			request := func(cmd string, timeout time.Duration) (string, error) {
				c, err := hostapd.Open(cfg.GlobalCtrl)
				if err != nil {
					return "", err
				}
				defer c.Close()
				return c.Request(cmd, timeout)
			}
			formErr = errors.Join(formErr, rollbackMLOFormation(created, token, current, request, nl80211.DeleteInterface))
			m.Detach()
		}
	}()
	for _, link := range cfg.Links {
		if _, err := os.Stat(filepath.Join("/sys/class/net", link.IfName)); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("backhaul: MLO member %s is not available for creation", link.IfName)
		}
		active, err := mloRegistered(g.Request, link.IfName)
		if err != nil || active {
			return nil, fmt.Errorf("backhaul: MLO supplicant slot %s is not available", link.IfName)
		}
	}
	if !netdevExists(cfg.MLDIfName) {
		if err := runTool(tool, "phy", cfg.MLDPhyName, "interface", "add", cfg.MLDIfName, "type", "managed"); err != nil {
			return nil, fmt.Errorf("backhaul: create multi-link device %s: %w", cfg.MLDIfName, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join("/sys/class/net", cfg.MLDIfName))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "lower_") {
			return nil, fmt.Errorf("backhaul: MLD %s already has a member", cfg.MLDIfName)
		}
	}
	if err := nl80211.SetInterfaceUp(cfg.MLDIfName); err != nil {
		return nil, fmt.Errorf("backhaul: bring %s up: %w", cfg.MLDIfName, err)
	}
	for _, l := range cfg.Links {
		// iw NEW_INTERFACE is exclusive. A colliding or ambiguous failure
		// supplies no receipt and never authorizes deleting that name.
		if err := runTool(tool, "phy", l.PhyName, "interface", "add", l.IfName, "type", "managed", "mld_iface", cfg.MLDIfName); err != nil {
			return nil, fmt.Errorf("backhaul: create link %s on %s: %w", l.IfName, l.PhyName, err)
		}
		r, err := current(l)
		if err != nil {
			return nil, err
		}
		created = append(created, r)
		if err := nl80211.SetInterfaceUp(l.IfName); err != nil {
			return nil, fmt.Errorf("backhaul: bring %s up: %w", l.IfName, err)
		}
	}
	if err := m.addMembers(token, created); err != nil {
		return nil, err
	}
	if err := m.wait(timeout); err != nil {
		return nil, err
	}
	m.members = make(map[string]mloMemberReceipt, len(created))
	for _, receipt := range created {
		m.members[receipt.link.IfName] = receipt
	}
	return m, nil
}

// join (re)adds every link to the supplicant from a freshly written file.
func (m *MLO) join() error {
	for _, l := range m.cfg.Links {
		_, _ = m.g.Request("INTERFACE_REMOVE "+l.IfName, 3*time.Second)
	}
	return m.addMembers("", nil)
}

func (m *MLO) addMembers(token string, created []mloMemberReceipt) error {
	addr, err := os.ReadFile("/sys/class/net/" + m.cfg.MLDIfName + "/address")
	if err != nil {
		return err
	}
	mldAddr := strings.TrimSpace(string(addr))
	for i, l := range m.cfg.Links {
		conf := mloLinkConf(m.cfg, l, mldAddr)
		if created != nil {
			got, err := readMLOMember(m.cfg.MLDIfName, l)
			if err != nil || got != created[i] {
				return fmt.Errorf("backhaul: MLO member %s changed before ADD", l.IfName)
			}
			conf = strings.Replace(conf, "network={\n", "network={\n\tid_str="+qc(token)+"\n", 1)
		}
		f, err := os.CreateTemp("/var/run", "wmeshd-mlo-*.conf")
		if err != nil {
			return err
		}
		_, err = f.WriteString(conf)
		err = errors.Join(err, f.Close())
		if err == nil {
			err = m.g.RequestOK(interfaceAddFileCmd(l.IfName, f.Name(), m.cfg.CtrlDir), 5*time.Second)
		}
		_ = os.Remove(f.Name())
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
	m := &MLO{cfg: cfg, g: g, members: make(map[string]mloMemberReceipt)}
	for _, link := range cfg.Links {
		if r, err := readMLOMember(cfg.MLDIfName, link); err == nil {
			m.members[link.IfName] = r
		}
	}
	return m, nil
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
