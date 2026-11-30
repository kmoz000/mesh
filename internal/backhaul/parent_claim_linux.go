//go:build linux

package backhaul

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
)

// ParentOwnershipProof is a separate local authority for adopting an existing
// station. A matching WPA STATUS alone does not prove wmeshd may reconfigure
// a platform-created interface or remove its network.
type ParentOwnershipProof interface {
	Verify(ifname string, ifindex int, networkID string, a ParentAssociation) error
}

// BackhaulOwnerMarkerProof accepts a short-lived root-owned marker staged by
// a guarded operator transition. A missing marker leaves the adopted station
// observation-only, as on the current T2 installation.
type BackhaulOwnerMarkerProof struct{ Path string }

func (p BackhaulOwnerMarkerProof) Verify(ifname string, ifindex int, networkID string, a ParentAssociation) error {
	if p.Path == "" || ifname == "" || ifindex <= 0 || networkID == "" || !validTrialAssociation(a) {
		return ErrParentTrialInvalid
	}
	dir, err := os.Lstat(filepath.Dir(p.Path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 || !rootOwned(dir) {
		return ErrParentTrialInvalid
	}
	f, err := os.Lstat(p.Path)
	if err != nil || !f.Mode().IsRegular() || f.Mode().Perm() != 0600 ||
		!rootOwned(f) || f.Size() > 256 || f.Size() == 0 ||
		time.Since(f.ModTime()) < 0 || time.Since(f.ModTime()) > 30*time.Second {
		return ErrParentTrialInvalid
	}
	data, err := os.ReadFile(p.Path)
	if err != nil {
		return ErrParentTrialInvalid
	}
	want := fmt.Sprintf("ifname=%s\nifindex=%d\nnetwork_id=%s\nbssid=%s\n",
		ifname, ifindex, networkID, formatCandidateMAC(a.BSSID))
	if string(data) != want {
		return ErrParentTrialInvalid
	}
	return nil
}

func rootOwned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}

// ClaimAdoptedParentLink performs only readback. It validates the one current
// supplicant network and a separate owner proof before returning a claimable
// Link. The caller must hold its manager work gate, atomically swap the link,
// and mark ownership only after this function succeeds.
func ClaimAdoptedParentLink(l *Link, proof ParentOwnershipProof) (*Link, error) {
	if l == nil || proof == nil || !l.attached() || l.netID != "" || l.ifindex <= 0 ||
		l.cfg.SSID == "" || l.cfg.SAEPassword == "" {
		return nil, ErrParentTrialInvalid
	}
	status, err := l.request(l.ifpfx+"STATUS", 2*time.Second)
	if err != nil || !statusMatches(l.cfg, status) {
		return nil, ErrParentTrialInvalid
	}
	bssid, ok := parseMAC(statusField(status, "bssid"))
	freq, ferr := strconv.ParseUint(statusField(status, "freq"), 10, 16)
	a := ParentAssociation{BSSID: bssid, SSID: statusField(status, "ssid"), FrequencyMHz: uint16(freq)}
	id := statusField(status, "id")
	if !ok || ferr != nil || !validTrialAssociation(a) || netIDFromReply(id) != id {
		return nil, ErrParentTrialInvalid
	}
	list, err := l.request(l.ifpfx+"LIST_NETWORKS", 2*time.Second)
	if err != nil || !oneCurrentNetwork(list, id, l.cfg.SSID, a.BSSID) {
		return nil, ErrParentTrialInvalid
	}
	for field, want := range map[string]string{
		"ssid": qc(l.cfg.SSID), "key_mgmt": "SAE", "ieee80211w": "2",
	} {
		value, err := l.request(l.ifpfx+"GET_NETWORK "+id+" "+field, 2*time.Second)
		if err != nil || strings.TrimSpace(value) != want {
			return nil, ErrParentTrialInvalid
		}
	}
	lock, err := l.request(l.ifpfx+"GET_NETWORK "+id+" bssid", 2*time.Second)
	if err != nil {
		return nil, ErrParentTrialInvalid
	}
	lock = strings.TrimSpace(lock)
	if lock != "any" && !strings.EqualFold(lock, formatCandidateMAC(a.BSSID)) {
		return nil, ErrParentTrialInvalid
	}
	if err := proof.Verify(l.cfg.IfName, l.ifindex, id, a); err != nil {
		return nil, err
	}
	conn, err := hostapd.Open(l.cfg.withDefaults().GlobalCtrl)
	if err != nil {
		return nil, err
	}
	return &Link{cfg: l.cfg, ifindex: l.ifindex, netID: id, ifpfx: l.ifpfx, g: conn}, nil
}

func oneCurrentNetwork(list, id, ssid string, bssid [6]byte) bool {
	count := 0
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 4 || !strings.Contains(fields[3], "[CURRENT]") {
			continue
		}
		count++
		if fields[0] != id || fields[1] != ssid ||
			fields[2] != "any" && !strings.EqualFold(fields[2], formatCandidateMAC(bssid)) {
			return false
		}
	}
	return count == 1
}
