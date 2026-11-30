//go:build linux

package routefailover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
)

// PrimaryRepairProof authorizes reassociation of the existing MLD supplicant
// profile. It never creates a VIF, changes a network, or changes a route.
type PrimaryRepairProof struct {
	ControlSocket string
	SSID          string
	MLDAddress    string
}

func (p PrimaryRepairProof) validate(primary string) error {
	mac, err := net.ParseMAC(p.MLDAddress)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() != p.MLDAddress ||
		p.SSID == "" || len(p.SSID) > 32 || !filepath.IsAbs(p.ControlSocket) ||
		filepath.Base(p.ControlSocket) != primary {
		return errors.New("primary repair needs exact MLD identity, SSID and per-interface control socket")
	}
	return nil
}

func (p PrimaryRepairProof) open(primary string) (*hostapd.Conn, error) {
	if err := p.validate(primary); err != nil {
		return nil, err
	}
	dir, err := os.Lstat(filepath.Dir(p.ControlSocket))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0027 != 0 || !rootOwned(dir) || !rootGroup(dir) {
		return nil, errors.New("primary repair control directory is not private and root-owned")
	}
	fi, err := os.Lstat(p.ControlSocket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode()&os.ModeSymlink != 0 || !rootOwned(fi) {
		return nil, errors.New("primary repair control socket is not root-owned")
	}
	return hostapd.Open(p.ControlSocket)
}

func rootOwned(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}

func rootGroup(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Gid == 0
}

func repairRequest(ctrl *hostapd.Conn, command string) (string, error) {
	value, err := ctrl.Request(command, 500*time.Millisecond)
	return strings.TrimSpace(value), err
}

func exactRepairProfile(ctrl *hostapd.Conn, id, ssid, pin string) error {
	list, err := repairRequest(ctrl, "LIST_NETWORKS")
	if err != nil {
		return err
	}
	rows := strings.Split(strings.TrimSpace(list), "\n")
	if len(rows) != 2 {
		return errors.New("primary repair requires exactly one configured network")
	}
	fields := strings.Split(rows[1], "\t")
	if len(fields) < 4 || fields[0] != id || fields[1] != ssid ||
		!strings.Contains(fields[3], "[CURRENT]") ||
		(fields[2] != "any" && fields[2] != pin) {
		return errors.New("primary repair current network is not uniquely pinned")
	}
	for _, item := range []struct{ field, want string }{
		{"ssid", strconv.Quote(ssid)},
		{"ieee80211w", "2"},
	} {
		got, err := repairRequest(ctrl, "GET_NETWORK "+id+" "+item.field)
		if err != nil || got != item.want {
			return fmt.Errorf("primary repair profile %s differs from verified network", item.field)
		}
	}
	got, err := repairRequest(ctrl, "GET_NETWORK "+id+" bssid")
	if err != nil || got != pin && !(got == "FAIL" && fields[2] == "any") {
		return errors.New("primary repair network BSSID policy changed")
	}
	return nil
}

func verifyPrimaryControl(ctx context.Context, ctrl *hostapd.Conn, primary string, device stationDevice, proof PrimaryRepairProof, selected *string, previousTarget string) error {
	status, err := repairRequest(ctrl, "STATUS")
	if err != nil {
		return err
	}
	if statusField(status, "wpa_state") != "COMPLETED" || statusField(status, "ap_mld_addr") != proof.MLDAddress ||
		statusField(status, "ssid") != proof.SSID || statusField(status, "address") != device.mac ||
		statusField(status, "pmf") != "2" || statusField(status, "wifi_generation") != "7" {
		return errors.New("primary MLD status identity or protection changed")
	}
	security := statusField(status, "key_mgmt")
	if security != "SAE" && security != "OWE" {
		return errors.New("primary MLD security is not protected SAE or OWE")
	}
	id := statusField(status, "id")
	n, err := strconv.Atoi(id)
	if err != nil || n < 0 || strconv.Itoa(n) != id {
		return errors.New("primary MLD network ID is not exact")
	}
	link, err := stationLink(ctx, primary)
	if err != nil || !strings.HasPrefix(link, "Connected to "+proof.MLDAddress+" ") || !strings.Contains(link, "\n\tLink ") {
		return errors.New("primary MLD kernel association is not exact")
	}
	pin, err := repairRequest(ctrl, "GET_NETWORK "+id+" bssid")
	if err != nil {
		return err
	}
	if pin != "FAIL" && pin != proof.MLDAddress {
		found := false
		for _, line := range strings.Split(link, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 4 && fields[0] == "Link" && fields[2] == "BSSID" && fields[3] == pin {
				found = true
			}
		}
		if !found {
			return errors.New("primary MLD network pin is not an affiliated AP BSSID")
		}
	}
	if pin == "FAIL" {
		pin = "any"
	}
	if err := exactRepairProfile(ctrl, id, proof.SSID, pin); err != nil {
		return err
	}
	gotSecurity, err := repairRequest(ctrl, "GET_NETWORK "+id+" key_mgmt")
	if err != nil || gotSecurity != security {
		return errors.New("primary MLD network security changed")
	}
	if selected != nil {
		bssid, err := repairTargetBSSID(ctrl, link, proof.SSID, previousTarget)
		if err != nil {
			return err
		}
		*selected = bssid
	}
	return nil
}

func repairTargetBSSID(ctrl *hostapd.Conn, link, ssid, previousTarget string) (string, error) {
	lines := strings.Split(link, "\n")
	var firstEligible string
	for i, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 4 || fields[0] != "Link" || fields[2] != "BSSID" {
			continue
		}
		if i+1 >= len(lines) {
			continue
		}
		frequency := strings.Fields(lines[i+1])
		if len(frequency) != 2 || frequency[0] != "freq:" {
			continue
		}
		linkMHz, err := strconv.ParseFloat(frequency[1], 64)
		if err != nil || linkMHz <= 0 {
			continue
		}
		bssid := fields[3]
		mac, err := net.ParseMAC(bssid)
		if err != nil || mac.String() != bssid || mac[0]&1 != 0 {
			continue
		}
		bss, err := repairRequest(ctrl, "BSS "+bssid)
		if err == nil && statusField(bss, "bssid") == bssid && statusField(bss, "ssid") == ssid {
			freq, err := strconv.Atoi(statusField(bss, "freq"))
			if err == nil && float64(freq) == linkMHz {
				if firstEligible == "" {
					firstEligible = bssid
				}
				if bssid != previousTarget {
					return bssid, nil
				}
			}
		}
	}
	if firstEligible != "" {
		return firstEligible, nil
	}
	return "", errors.New("primary repair has no cached affiliated AP BSS")
}

func verifyPrimaryRepairIdentity(ctx context.Context, primary string, device stationDevice, proof PrimaryRepairProof) error {
	ctrl, err := proof.open(primary)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	return verifyPrimaryControl(ctx, ctrl, primary, device, proof, nil, "")
}

func readKernelBootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b)), err
}

func (m *Manager) reassociatePrimary(ctx context.Context, p ServicePolicy, mlo, single stationDevice,
	check serviceCheck, standby func(context.Context, Config) error, bootID, previousTarget string, attempted *bool, selected *string) error {
	if p.PrimaryRepair == nil || p.SamePHY != nil {
		return errors.New("primary repair is not enabled for disjoint standby")
	}
	if err := verifyRepairRadios(m.cfg.MLO, m.cfg.Single); err != nil {
		return err
	}
	if boot, err := readKernelBootID(); err != nil || boot != bootID {
		return errors.New("primary repair kernel boot identity changed")
	}
	for _, item := range []struct {
		name string
		want stationDevice
	}{{m.cfg.MLO, mlo}, {m.cfg.Single, single}} {
		got, err := readStationDevice(item.name)
		if err != nil || got != item.want {
			return fmt.Errorf("primary repair station %s changed", item.name)
		}
	}
	if err := standby(ctx, m.cfg); err != nil {
		return err
	}
	if err := m.owned(m.cfg.Single); err != nil {
		return err
	}
	owners, err := m.ops.AddressOwners(p.PrimarySource.String())
	if err != nil || len(owners) != 1 || owners[0] != m.cfg.MLO {
		return errors.New("primary repair independent source is not exclusively on MLD")
	}
	ctrl, err := p.PrimaryRepair.open(m.cfg.MLO)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	if err := verifyPrimaryControl(ctx, ctrl, m.cfg.MLO, mlo, *p.PrimaryRepair, nil, ""); err != nil {
		return err
	}
	// A route-check error is not a failed TCP dial and cannot trigger repair.
	ok, err := check(ctx, m.cfg.MLO, p.PrimarySource, p.Endpoint)
	if err != nil || ok {
		return errors.New("primary repair no longer has a clean service failure")
	}
	ok, err = check(ctx, m.cfg.Single, netip.MustParsePrefix(m.cfg.Address).Addr(), p.Endpoint)
	if err != nil || !ok {
		return errors.New("primary repair fallback service is not healthy")
	}
	if err := m.owned(m.cfg.Single); err != nil {
		return err
	}
	var target string
	if err := verifyPrimaryControl(ctx, ctrl, m.cfg.MLO, mlo, *p.PrimaryRepair, &target, previousTarget); err != nil {
		return err
	}
	if err := verifyRepairRadios(m.cfg.MLO, m.cfg.Single); err != nil {
		return err
	}
	if boot, err := readKernelBootID(); err != nil || boot != bootID {
		return errors.New("primary repair kernel boot changed before directed roam")
	}
	if current, err := readStationDevice(m.cfg.MLO); err != nil || current != mlo {
		return errors.New("primary repair MLD device changed before directed roam")
	}
	if current, err := readStationDevice(m.cfg.Single); err != nil || current != single {
		return errors.New("primary repair standby device changed before directed roam")
	}
	if err := m.owned(m.cfg.Single); err != nil {
		return err
	}
	owners, err = m.ops.AddressOwners(p.PrimarySource.String())
	if err != nil || len(owners) != 1 || owners[0] != m.cfg.MLO {
		return errors.New("primary repair source changed before directed roam")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	*attempted = true
	*selected = target
	return ctrl.RequestOK("ROAM "+target, 500*time.Millisecond)
}
