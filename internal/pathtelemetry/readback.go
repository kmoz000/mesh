package pathtelemetry

import (
	"strings"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/hostapd"
)

func knownAKM(raw string) (uint8, bool) {
	fields := strings.Fields(strings.ReplaceAll(raw, "+", " "))
	if len(fields) == 0 {
		return 0, false
	}
	var mask uint8
	for _, field := range fields {
		switch field {
		case "SAE":
			mask |= AKMSAE
		case "PSK", "WPA-PSK":
			mask |= AKMPSK
		case "OWE":
			mask |= AKMOWE
		case "EAP", "WPA-EAP":
			mask |= AKMEAP
		default:
			return 0, false
		}
	}
	return mask, true
}

// APFromReadback copies only AP identity/security metadata. Unknown PMF stays
// unknown, which prevents a later actuator from treating this as complete.
func APFromReadback(a hostapd.APIdentity, radio uint8, now time.Time, maxAge time.Duration) (APBSS, bool) {
	if now.IsZero() || maxAge <= 0 || a.ObservedAt.IsZero() || a.ObservedAt.After(now) ||
		now.Sub(a.ObservedAt) > maxAge || a.FrequencyMHz < 0 || a.FrequencyMHz > 7125 {
		return APBSS{}, false
	}
	mask, known := knownAKM(a.AKM)
	out := APBSS{Radio: radio, BSSID: a.BSSID, FrequencyMHz: uint16(a.FrequencyMHz), SSID: a.SSID,
		Security: Security{AKM: mask, AKMKnown: known, PMF: a.PMF, PMFKnown: a.PMFKnown}}
	return out, validMAC(out.BSSID) && validFreq(out.FrequencyMHz) && validSSID(out.SSID) && validSecurity(out.Security)
}

// CandidateFromCache refreshes the age at Report generation. It does not
// declare the scan-cache advertisement authenticated or forward-reachable.
func CandidateFromCache(c backhaul.Candidate, radio uint8, now time.Time) (Candidate, bool) {
	if now.IsZero() || c.ObservedAt.IsZero() || c.ObservedAt.After(now) ||
		c.FrequencyMHz < 0 || c.FrequencyMHz > 7125 || c.SignalDBm >= 0 || c.SignalDBm < -127 {
		return Candidate{}, false
	}
	age := now.Sub(c.ObservedAt)
	if age > MaxAgeMS*time.Millisecond {
		return Candidate{}, false
	}
	mask, known := knownAKM(c.AKMAdvertised)
	out := Candidate{Radio: radio, BSSID: c.BSSID, FrequencyMHz: uint16(c.FrequencyMHz), SignalDBm: int8(c.SignalDBm),
		AgeMS: uint16(age / time.Millisecond), SSID: c.SSID,
		Security: Security{AKM: mask, AKMKnown: known, PMF: c.PMF, PMFKnown: c.PMFKnown}}
	return out, validMAC(out.BSSID) && validFreq(out.FrequencyMHz) && validSSID(out.SSID) &&
		out.SignalDBm < 0 && out.SignalDBm >= -127 && validSecurity(out.Security)
}
