//go:build linux

package routefailover

import (
	"context"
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
)

// SamePHYProof names a pre-existing, independent SAE/PMF station profile.
// This mode never creates a BSS or supplicant profile and never changes MLO.
// The exact AP PHY cannot be attested over the air; the operator provisions
// the separate BSS on the surviving AP PHY and these readbacks prove the
// client's station PHY, profile, association and live service path.
type SamePHYProof struct {
	ControlSocket string
	SSID          string
	BSSID         string
	MLDAddress    string
}

func (p SamePHYProof) validate(single string) error {
	for _, mac := range []string{p.BSSID, p.MLDAddress} {
		m, err := net.ParseMAC(mac)
		if err != nil || len(m) != 6 || m[0]&1 != 0 || m.String() != mac {
			return errors.New("same-PHY fallback needs exact unicast AP identities")
		}
	}
	if p.BSSID == p.MLDAddress || p.SSID == "" || len(p.SSID) > 32 ||
		!filepath.IsAbs(p.ControlSocket) || filepath.Base(p.ControlSocket) != single {
		return errors.New("same-PHY fallback needs exact standby SSID and control socket")
	}
	fi, err := os.Lstat(p.ControlSocket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode()&os.ModeSymlink != 0 || fi.Sys() == nil {
		return errors.New("same-PHY standby control socket is not an existing socket")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Uid != 0 {
		return errors.New("same-PHY standby control socket must be root-owned")
	}
	return nil
}

func stationPHY(name string) (string, error) {
	b, err := os.ReadFile("/sys/class/net/" + name + "/phy80211/index")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if _, err := strconv.ParseUint(id, 10, 32); err != nil {
		return "", err
	}
	return id, nil
}

func stationLink(ctx context.Context, name string) (string, error) {
	read, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	b, err := exec.CommandContext(read, "iw", "dev", name, "link").Output()
	return string(b), err
}

func statusField(reply, name string) string {
	var value string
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

func independentSingleLink(reply, bssid string) bool {
	return strings.HasPrefix(reply, "Connected to "+bssid+" ") && !strings.Contains(reply, "\n\tLink ")
}

func verifySamePHY(ctx context.Context, cfg Config, p SamePHYProof, requirePrimary bool) error {
	if err := p.validate(cfg.Single); err != nil {
		return err
	}
	a, err := stationPHY(cfg.MLO)
	if err != nil {
		return err
	}
	b, err := stationPHY(cfg.Single)
	if err != nil || a != b {
		return errors.New("same-PHY standby is not on the MLO station PHY")
	}
	mlo, err := stationLink(ctx, cfg.MLO)
	if err != nil {
		return err
	}
	connectedMLD := strings.HasPrefix(mlo, "Connected to "+p.MLDAddress+" ") && strings.Contains(mlo, "\n\tLink ")
	if requirePrimary && !connectedMLD || !requirePrimary && !connectedMLD && !strings.HasPrefix(mlo, "Not connected.") {
		return errors.New("primary MLD identity changed or its baseline is not associated")
	}
	standby, err := stationLink(ctx, cfg.Single)
	if err != nil {
		return err
	}
	if strings.TrimSpace(standby) == "Not connected." {
		if err := verifyManagedStation(ctx, cfg.Single); err != nil {
			return err
		}
		return errStandbyDetached
	}
	if !independentSingleLink(standby, p.BSSID) {
		return errors.New("single-link standby BSSID is not associated")
	}
	iface, err := net.InterfaceByName(cfg.Single)
	if err != nil {
		return err
	}
	ctrl, err := hostapd.Open(p.ControlSocket)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	request := func(command string) (string, error) {
		v, err := ctrl.Request(command, 500*time.Millisecond)
		return strings.TrimSpace(v), err
	}
	status, err := request("STATUS")
	if err != nil || statusField(status, "wpa_state") != "COMPLETED" ||
		statusField(status, "bssid") != p.BSSID || statusField(status, "ssid") != p.SSID ||
		statusField(status, "key_mgmt") != "SAE" || statusField(status, "pmf") != "2" ||
		statusField(status, "address") != iface.HardwareAddr.String() {
		return errors.New("standby SAE/PMF association identity not verified")
	}
	id := statusField(status, "id")
	n, err := strconv.Atoi(id)
	if err != nil || n < 0 || strconv.Itoa(n) != id {
		return errors.New("standby profile ID not verified")
	}
	for _, field := range []struct{ name, want string }{
		{"ssid", strconv.Quote(p.SSID)}, {"key_mgmt", "SAE"}, {"ieee80211w", "2"},
	} {
		got, err := request("GET_NETWORK " + id + " " + field.name)
		if err != nil || got != field.want {
			return fmt.Errorf("standby %s profile changed", field.name)
		}
	}
	return nil
}

// RecoverSamePHYService is an explicit opt-in for a separately provisioned
// single-link BSS on the surviving AP PHY. It moves only the dedicated routed
// address after repeated primary TCP loss and independent standby service.
func (m *Manager) RecoverSamePHYService(ctx context.Context, standby netip.Addr, dst netip.AddrPort, p SamePHYProof, out io.Writer) error {
	if err := verifySamePHY(ctx, m.cfg, p, true); err != nil {
		return err
	}
	recheck := func(ctx context.Context, cfg Config) error {
		return verifySamePHY(ctx, cfg, p, false)
	}
	return m.recoverService(ctx, standby, dst, out, tcpService, recheck, 250*time.Millisecond, "service_verified_on_same_phy_fallback")
}
