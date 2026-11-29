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
	if !ownedChannelMatches(channel, statusFreq, fields["op_class"], fields["hw_mode"]) {
		return a, ErrOwnedPMF
	}
	pmf, err := strconv.ParseUint(fields["ieee80211w"], 10, 8)
	if err != nil || pmf > 2 || (a.PMFKnown && a.PMF != uint8(pmf)) {
		return a, ErrOwnedPMF
	}
	a.PMF, a.PMFKnown = uint8(pmf), true
	return a, nil
}

// A channel number alone is ambiguous across bands. Match the live frequency
// against the configured primary channel and any explicit operating class.
func ownedChannelMatches(ch, freq int, class, mode string) bool {
	var allowed bool
	var first, last int
	switch {
	case freq >= 2412 && freq <= 2484:
		allowed = (mode == "" || mode == "g" || mode == "b") &&
			((ch >= 1 && ch <= 13 && freq == 2407+5*ch) || (ch == 14 && freq == 2484))
		first, last = 81, 84
	case freq >= 5000 && freq < 5925:
		allowed = (mode == "" || mode == "a") && ch > 0 && ch <= 184 && freq == 5000+5*ch
		first, last = 115, 130
	case freq >= 5935 && freq <= 7115:
		allowed = (mode == "" || mode == "a") &&
			((ch == 2 && freq == 5935) || (ch >= 1 && ch <= 233 && ch%4 == 1 && freq == 5950+5*ch))
		first, last = 131, 137
	}
	if !allowed || class == "" {
		return allowed
	}
	n, err := strconv.Atoi(class)
	if n == 136 || freq == 5935 {
		return n == 136 && freq == 5935
	}
	return err == nil && n >= first && n <= last
}
