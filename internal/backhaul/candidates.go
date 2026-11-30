package backhaul

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// Candidate is a cached, unassociated BSS observation. AKM and flags are
// advertisements, not proof that a station can authenticate or forward there.
type Candidate struct {
	BSSID         [6]byte
	SSID          string
	FrequencyMHz  int
	SignalDBm     int
	AKMAdvertised string
	Flags         string
	PMF           uint8
	PMFKnown      bool
	ObservedAt    time.Time
	Age           time.Duration
}

const MaxCachedCandidates = 16

type candidateRow struct {
	bssid  [6]byte
	ssid   string
	freq   int
	signal int
	flags  string
}

// candidateRows parses SCAN_RESULTS without treating its rows as fresh. The
// BSS detail record's age is checked separately before any row is returned.
func candidateRows(results, ssid string, maxRows int) []candidateRow {
	if ssid == "" || maxRows <= 0 || maxRows > MaxCachedCandidates {
		return nil
	}
	rows := make([]candidateRow, 0, maxRows)
	seen := make(map[[6]byte]bool)
	for _, line := range strings.Split(results, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 5 || fields[4] != ssid {
			continue
		}
		mac, ok := parseMAC(fields[0])
		if !ok || mac == ([6]byte{}) || mac[0]&1 != 0 || seen[mac] {
			continue
		}
		freq, ferr := strconv.Atoi(fields[1])
		signal, serr := strconv.Atoi(fields[2])
		if ferr != nil || serr != nil || freq < 2400 || freq > 7125 || signal > 0 || signal < -127 {
			continue
		}
		seen[mac] = true
		rows = append(rows, candidateRow{mac, ssid, freq, signal, fields[3]})
		if len(rows) == maxRows {
			break
		}
	}
	return rows
}

// candidateFromDetail checks identity, age and security advertisements from
// a BSS detail response. No missing age or security value is inferred.
func candidateFromDetail(row candidateRow, detail string, now time.Time, maxAge time.Duration) (Candidate, bool) {
	if now.IsZero() || maxAge <= 0 || strings.HasPrefix(strings.TrimSpace(detail), "FAIL") ||
		!strings.EqualFold(statusField(detail, "bssid"), formatCandidateMAC(row.bssid)) ||
		statusField(detail, "ssid") != row.ssid ||
		statusField(detail, "freq") != strconv.Itoa(row.freq) {
		return Candidate{}, false
	}
	seconds, err := strconv.ParseInt(statusField(detail, "age"), 10, 64)
	if err != nil || seconds < 0 || seconds > int64(maxAge/time.Second) {
		return Candidate{}, false
	}
	flags := statusField(detail, "flags")
	if flags == "" {
		flags = row.flags
	}
	a := Candidate{
		BSSID: row.bssid, SSID: row.ssid, FrequencyMHz: row.freq,
		SignalDBm: row.signal, Flags: flags,
		ObservedAt: now.Add(-time.Duration(seconds) * time.Second),
		Age:        time.Duration(seconds) * time.Second,
	}
	switch {
	case strings.Contains(flags, "FT/SAE"):
		a.AKMAdvertised = "FT-SAE"
	case strings.Contains(flags, "PSK+SAE") || strings.Contains(flags, "SAE+PSK"):
		a.AKMAdvertised = "PSK+SAE"
	case strings.Contains(flags, "-SAE-"):
		a.AKMAdvertised = "SAE"
	case strings.Contains(flags, "-PSK-"):
		a.AKMAdvertised = "PSK"
	}
	if v := statusField(detail, "ieee80211w"); v != "" {
		n, err := strconv.ParseUint(v, 10, 8)
		if err != nil || n > 2 {
			return Candidate{}, false
		}
		a.PMF, a.PMFKnown = uint8(n), true
	}
	for _, key := range []string{"ie", "beacon_ie"} {
		if raw := statusField(detail, key); raw != "" {
			akm, pmf, ok := cachedRSN(raw)
			if !ok || a.AKMAdvertised != akm || (a.PMFKnown && a.PMF != pmf) {
				// Retain the BSS as telemetry but withhold trial security proof.
				a.PMF, a.PMFKnown = 0, false
				break
			}
			a.PMF, a.PMFKnown = pmf, true
		}
	}
	return a, true
}

func formatCandidateMAC(mac [6]byte) string {
	const hex = "0123456789abcdef"
	var b [17]byte
	for i, v := range mac {
		j := i * 3
		b[j], b[j+1] = hex[v>>4], hex[v&15]
		if i < 5 {
			b[j+2] = ':'
		}
	}
	return string(b[:])
}

func sortCandidates(c []Candidate) {
	sort.Slice(c, func(i, j int) bool {
		for k := range c[i].BSSID {
			if c[i].BSSID[k] != c[j].BSSID[k] {
				return c[i].BSSID[k] < c[j].BSSID[k]
			}
		}
		return false
	})
}

// ProtectedSAENeighbor checks the advertised identity and RSN parameters of
// one exact BSS before reconnecting a managed WPA3 station to its own ESS.
func ProtectedSAENeighbor(detail string, bssid [6]byte, ssid string, maxAge time.Duration) bool {
	freq, err := strconv.Atoi(statusField(detail, "freq"))
	if err != nil || freq <= 0 || ssid == "" {
		return false
	}
	c, ok := candidateFromDetail(candidateRow{bssid: bssid, ssid: ssid, freq: freq}, detail, time.Now(), maxAge)
	return ok && c.AKMAdvertised == "SAE" && c.PMFKnown && c.PMF == 2
}

// ProtectedFTSAENeighbor requires exact FT-SAE, mandatory PMF, and a matching
// mobility domain. The caller must still verify target authorization.
func ProtectedFTSAENeighbor(detail string, bssid [6]byte, ssid, mobilityDomain string, maxAge time.Duration) bool {
	freq, err := strconv.Atoi(statusField(detail, "freq"))
	if err != nil || freq <= 0 || ssid == "" || len(mobilityDomain) != 4 {
		return false
	}
	c, ok := candidateFromDetail(candidateRow{bssid: bssid, ssid: ssid, freq: freq}, detail, time.Now(), maxAge)
	if !ok || c.AKMAdvertised != "FT-SAE" || !c.PMFKnown || c.PMF != 2 {
		return false
	}
	found := false
	for _, key := range []string{"ie", "beacon_ie"} {
		if raw := statusField(detail, key); raw != "" {
			md, ok := cachedMobilityDomain(raw)
			if !ok || md != strings.ToLower(mobilityDomain) {
				return false
			}
			found = true
		}
	}
	return found
}

// ProtectedFTSAEPair ties the target's mobility domain to the currently
// associated source BSS rather than trusting a free-form caller value.
func ProtectedFTSAEPair(sourceDetail, targetDetail string, source, target [6]byte, ssid string, maxAge time.Duration) bool {
	for _, key := range []string{"ie", "beacon_ie"} {
		if raw := statusField(sourceDetail, key); raw != "" {
			md, ok := cachedMobilityDomain(raw)
			return ok && ProtectedFTSAENeighbor(sourceDetail, source, ssid, md, maxAge) &&
				ProtectedFTSAENeighbor(targetDetail, target, ssid, md, maxAge)
		}
	}
	return false
}
