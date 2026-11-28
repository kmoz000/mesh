package hostapd

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// APIdentity is a read-only observation of one hostapd BSS. Security fields
// are explicit: an absent PMF/AKM readback is unknown, never inferred from
// the daemon's intended configuration.
type APIdentity struct {
	BSSID        [6]byte
	SSID         string
	AKM          string
	FrequencyMHz int
	PMF          uint8
	PMFKnown     bool
	ObservedAt   time.Time
}

// Complete reports whether all fields needed to compare a target BSS are
// actually present in the control-socket replies.
func (a APIdentity) Complete() bool {
	return a.BSSID != ([6]byte{}) && a.SSID != "" && a.AKM != "" &&
		a.FrequencyMHz > 0 && a.PMFKnown
}

func configField(reply, key string) string {
	for _, line := range strings.Split(reply, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && k == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func firstField(reply string, names ...string) string {
	for _, name := range names {
		if v := configField(reply, name); v != "" {
			return v
		}
	}
	return ""
}

// ParseAPIdentity requires agreement where STATUS and GET_CONFIG both expose
// an identity. It does not parse or return credential fields.
func ParseAPIdentity(status, config string, now time.Time) (APIdentity, error) {
	if now.IsZero() || strings.HasPrefix(strings.TrimSpace(status), "FAIL") ||
		strings.HasPrefix(strings.TrimSpace(config), "FAIL") {
		return APIdentity{}, errors.New("hostapd: missing AP identity readback")
	}
	statusBSSID := firstField(status, "bssid[0]", "bssid")
	configBSSID := firstField(config, "bssid")
	if statusBSSID != "" && configBSSID != "" && !strings.EqualFold(statusBSSID, configBSSID) {
		return APIdentity{}, errors.New("hostapd: BSSID readbacks disagree")
	}
	bssid, ok := parseMAC(firstNonempty(statusBSSID, configBSSID))
	if !ok || bssid == ([6]byte{}) || bssid[0]&1 != 0 {
		return APIdentity{}, errors.New("hostapd: invalid AP BSSID")
	}
	statusSSID := firstField(status, "ssid[0]", "ssid")
	configSSID := firstField(config, "ssid")
	if statusSSID != "" && configSSID != "" && statusSSID != configSSID {
		return APIdentity{}, errors.New("hostapd: SSID readbacks disagree")
	}
	ssid := firstNonempty(statusSSID, configSSID)
	if ssid == "" {
		return APIdentity{}, errors.New("hostapd: AP SSID unavailable")
	}
	a := APIdentity{BSSID: bssid, SSID: ssid, ObservedAt: now}
	a.AKM = firstField(config, "key_mgmt", "wpa_key_mgmt")
	if a.AKM == "" {
		a.AKM = firstField(status, "key_mgmt", "wpa_key_mgmt")
	}
	if f, err := strconv.Atoi(firstField(status, "freq", "frequency")); err == nil && f > 0 && f <= 7125 {
		a.FrequencyMHz = f
	}
	if a.FrequencyMHz == 0 {
		if f, err := strconv.Atoi(firstField(config, "freq", "frequency")); err == nil && f > 0 && f <= 7125 {
			a.FrequencyMHz = f
		}
	}
	for _, reply := range []string{config, status} {
		if v := firstField(reply, "ieee80211w", "pmf"); v != "" {
			if n, err := strconv.ParseUint(v, 10, 8); err == nil && n <= 2 {
				a.PMF, a.PMFKnown = uint8(n), true
				break
			}
		}
	}
	return a, nil
}

func firstNonempty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
