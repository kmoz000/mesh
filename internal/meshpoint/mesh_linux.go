//go:build linux

package meshpoint

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
)

// Group is a running 802.11s mesh point.
type Group struct {
	cfg     Config
	ifindex int
	ifpfx   string
	g       *hostapd.Conn
}

// Form creates, secures and activates an 802.11s interface. Every partially
// completed step is rolled back if formation fails.
func Form(cfg Config, timeout time.Duration) (*Group, error) {
	cfg = cfg.withDefaults()
	if err := validate(cfg); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if err := nl80211.NewMeshInterface(cfg.Phy, cfg.IfName); err != nil {
		return nil, fmt.Errorf("meshpoint: create %q on phy%d: %w", cfg.IfName, cfg.Phy, err)
	}
	m := &Group{cfg: cfg, ifpfx: "IFNAME=" + cfg.IfName + " "}
	ok := false
	defer func() {
		if !ok {
			_ = m.Teardown()
		}
	}()
	if err := setInterfaceUp(cfg.IfName); err != nil {
		return nil, fmt.Errorf("meshpoint: bring %q up: %w", cfg.IfName, err)
	}
	ix, err := nlwifi.IfIndex(cfg.IfName)
	if err != nil {
		return nil, fmt.Errorf("meshpoint: resolve %q: %w", cfg.IfName, err)
	}
	m.ifindex = ix

	g, err := hostapd.Open(cfg.GlobalCtrl)
	if err != nil {
		return nil, fmt.Errorf("meshpoint: open global supplicant: %w", err)
	}
	m.g = g
	if err := g.RequestOK(interfaceAddCmd(cfg.IfName, cfg.CtrlDir), 3*time.Second); err != nil {
		if _, statusErr := g.Request(m.ifpfx+"STATUS", 2*time.Second); statusErr != nil {
			return nil, fmt.Errorf("meshpoint: adopt %q: %w", cfg.IfName, err)
		}
	}
	_ = g.RequestOK(m.ifpfx+"SET sae_pwe 2", 2*time.Second)
	reply, err := g.Request(m.ifpfx+"ADD_NETWORK", 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("meshpoint: ADD_NETWORK: %w", err)
	}
	id := networkID(reply)
	if id == "" {
		return nil, fmt.Errorf("meshpoint: ADD_NETWORK returned %q", strings.TrimSpace(reply))
	}
	for _, cmd := range netCommands(cfg, id) {
		if err := g.RequestOK(m.ifpfx+cmd, 3*time.Second); err != nil {
			return nil, fmt.Errorf("meshpoint: %q: %w", cmd, err)
		}
	}
	if err := m.waitActive(timeout); err != nil {
		return nil, err
	}
	if cfg.Bridge != "" {
		if err := bridgeInterface(cfg.Bridge, cfg.IfName, true); err != nil {
			return nil, fmt.Errorf("meshpoint: attach %s to %s: %w", cfg.IfName, cfg.Bridge, err)
		}
	}
	ok = true
	return m, nil
}

func (m *Group) waitActive(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		active, err := m.Active()
		if err == nil && active {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("meshpoint: %s did not activate within %s", m.cfg.IfName, timeout)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// Active reports whether wpa_supplicant completed mesh-group formation.
func (m *Group) Active() (bool, error) {
	st, err := m.g.Request(m.ifpfx+"STATUS", 2*time.Second)
	return statusActive(st), err
}

// Peers returns the currently peered mesh points and their kernel metrics.
func (m *Group) Peers() ([]nlwifi.Station, error) {
	return nlwifi.Stations(m.ifindex)
}

func (m *Group) IfName() string { return m.cfg.IfName }

// Attach opens the control channel for an existing mesh vdev.
func Attach(cfg Config) (*Group, error) {
	cfg = cfg.withDefaults()
	if !validControlName(cfg.IfName) || (cfg.Bridge != "" && !validControlName(cfg.Bridge)) {
		return nil, errors.New("meshpoint: valid IfName and bridge are required")
	}
	g, err := hostapd.Open(cfg.GlobalCtrl)
	if err != nil {
		return nil, err
	}
	m := &Group{cfg: cfg, ifpfx: "IFNAME=" + cfg.IfName + " ", g: g}
	m.ifindex, _ = nlwifi.IfIndex(cfg.IfName)
	return m, nil
}

func (m *Group) Detach() {
	if m.g != nil {
		m.g.Close()
		m.g = nil
	}
}

// Remove tears down an interface by name even when the supplicant control
// socket is unavailable. Control-plane cleanup is attempted first; deleting
// the nl80211 vdev remains the authoritative runtime cleanup.
func Remove(cfg Config) error {
	cfg = cfg.withDefaults()
	if !validControlName(cfg.IfName) || (cfg.Bridge != "" && !validControlName(cfg.Bridge)) {
		return errors.New("meshpoint: valid IfName and bridge are required")
	}
	if _, err := nlwifi.IfIndex(cfg.IfName); err != nil {
		return nil // already absent
	}
	var first error
	if cfg.Bridge != "" {
		if err := bridgeInterface(cfg.Bridge, cfg.IfName, false); err != nil {
			first = err
		}
	}
	if g, err := hostapd.Open(cfg.GlobalCtrl); err == nil {
		pfx := "IFNAME=" + cfg.IfName + " "
		_, _ = g.Request(pfx+"REMOVE_NETWORK all", 2*time.Second)
		_, _ = g.Request("INTERFACE_REMOVE "+cfg.IfName, 2*time.Second)
		g.Close()
	}
	if ix, err := nlwifi.IfIndex(cfg.IfName); err == nil {
		if err := nl80211.DeleteInterface(ix); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Teardown removes only runtime state created for this mesh point. It never
// changes persistent wireless or firewall configuration.
func (m *Group) Teardown() error {
	var first error
	if m.cfg.Bridge != "" {
		if err := bridgeInterface(m.cfg.Bridge, m.cfg.IfName, false); err != nil {
			first = err
		}
	}
	if m.g != nil {
		_, _ = m.g.Request(m.ifpfx+"REMOVE_NETWORK all", 2*time.Second)
		_, _ = m.g.Request("INTERFACE_REMOVE "+m.cfg.IfName, 2*time.Second)
		m.g.Close()
		m.g = nil
	}
	if ix, err := nlwifi.IfIndex(m.cfg.IfName); err == nil {
		if err := nl80211.DeleteInterface(ix); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// PhyIndexOf resolves the wiphy index for a radio netdev.
func PhyIndexOf(radio string) (int, error) {
	b, err := os.ReadFile("/sys/class/net/" + radio + "/phy80211/index")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

const (
	ifNameSize   = 16
	ifReqSize    = 40
	siocGetFlags = 0x8913
	siocSetFlags = 0x8914
	siocBrAddIf  = 0x89a2
	siocBrDelIf  = 0x89a3
	interfaceUp  = 0x1
)

func validIfname(name string) bool {
	return name != "" && len(name) < ifNameSize && strings.IndexByte(name, 0) < 0
}

func setInterfaceUp(ifname string) error {
	if !validIfname(ifname) {
		return errors.New("invalid interface name")
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	var req [ifReqSize]byte
	copy(req[:ifNameSize], ifname)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), siocGetFlags, uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		return errno
	}
	flags := binary.NativeEndian.Uint16(req[ifNameSize : ifNameSize+2])
	binary.NativeEndian.PutUint16(req[ifNameSize:ifNameSize+2], flags|interfaceUp)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), siocSetFlags, uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		return errno
	}
	return nil
}

// bridgeInterface uses Linux's bridge ioctl with an ifindex in struct ifreq.
func bridgeInterface(bridge, member string, add bool) error {
	if !validIfname(bridge) || !validIfname(member) {
		return errors.New("invalid bridge or member interface")
	}
	memberIndex, err := nlwifi.IfIndex(member)
	if err != nil {
		return err
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	var req [ifReqSize]byte
	copy(req[:ifNameSize], bridge)
	binary.NativeEndian.PutUint32(req[ifNameSize:ifNameSize+4], uint32(memberIndex))
	cmd := uintptr(siocBrAddIf)
	if !add {
		cmd = siocBrDelIf
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), cmd, uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		// Detaching an already-detached interface is an idempotent success.
		if !add && (errno == syscall.EINVAL || errno == syscall.ENODEV) {
			return nil
		}
		return errno
	}
	return nil
}
