package hostapd

import (
	"errors"
	"strconv"
	"strings"
)

var ErrOwnedPMF = errors.New("hostapd: owned AP PMF could not be corroborated")

// EnrichOwnedPMF uses only a generated config already bound to this node's
// interface by the caller. STATUS must independently name this exact live BSS.
// It never returns config contents or infers PMF from SAE.
func EnrichOwnedPMF(a APIdentity, status, generated, iface, ctrlDir string) (APIdentity, error) {
	fields := make(map[string]string)
	for _, line := range strings.Split(generated, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		_, duplicate := fields[key]
		if !ok || duplicate { // duplicate security or identity fields fail closed
			return a, ErrOwnedPMF
		}
		fields[key] = value
	}
	if fields["interface"] != iface || fields["ctrl_interface"] != ctrlDir ||
		fields["ssid"] != a.SSID || fields["wpa"] != "2" || fields["wpa_key_mgmt"] != a.AKM {
		return a, ErrOwnedPMF
	}
	bssid, ok := parseMAC(firstField(status, "bssid[0]", "bssid"))
	if !ok || bssid != a.BSSID || firstField(status, "ssid[0]", "ssid") != a.SSID {
		return a, ErrOwnedPMF
	}
	statusFreq, err := strconv.Atoi(firstField(status, "freq", "frequency"))
	if err != nil || statusFreq != a.FrequencyMHz {
		return a, ErrOwnedPMF
	}
	channel, err := strconv.Atoi(fields["channel"])
	if err != nil || channel <= 0 {
		return a, ErrOwnedPMF
	}
	frequency := 5000 + channel*5
	if fields["op_class"] == "134" || fields["op_class"] == "137" {
		frequency = 5950 + channel*5
	}
	if frequency != statusFreq {
		return a, ErrOwnedPMF
	}
	pmf, err := strconv.ParseUint(fields["ieee80211w"], 10, 8)
	if err != nil || pmf > 2 || (a.PMFKnown && a.PMF != uint8(pmf)) {
		return a, ErrOwnedPMF
	}
	a.PMF, a.PMFKnown = uint8(pmf), true
	return a, nil
}
