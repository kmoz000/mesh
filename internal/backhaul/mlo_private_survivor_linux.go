//go:build linux

package backhaul

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

const survivorReadbackGrace = 2 * time.Second

// stationSurvivor is armed only after the caller has verified both members
// and both PMF profiles. A missing control reply is never a sign of forwarding.
type stationSurvivor struct {
	expected     string
	phase        string
	unknownSince time.Time
}

func newStationSurvivor(r StationTrialReceipt, name string) (stationSurvivor, error) {
	s := stationSurvivor{expected: name}
	if name == "" {
		return s, nil
	}
	for _, m := range r.Members {
		if m.Name == name {
			return s, nil
		}
	}
	return s, errors.New("expected survivor must name one member in the station receipt")
}

func foreignTrialStatus(m TrialMember, ssid, row string) bool {
	// DISCONNECTED/status transitions may omit identity and frequency or
	// clear the previous BSSID to all zeroes. Nonempty foreign values fail.
	if id := statusField(row, "id"); id != "" && id != "0" {
		return true
	}
	if statusComplete(row) {
		if suite := statusField(row, "key_mgmt"); suite != "" && suite != "SAE" {
			return true
		}
		if cipher := statusField(row, "pairwise_cipher"); cipher != "" && cipher != "CCMP" {
			return true
		}
	}
	for _, field := range [][2]string{{"address", m.MAC}, {"ssid", ssid}, {"bssid", m.BSSID}, {"freq", strconv.Itoa(m.Frequency)}} {
		k, want := field[0], field[1]
		got := statusField(row, k)
		if got != "" && got != want && !(k == "freq" && got == "0") && !(k == "bssid" && got == "00:00:00:00:00:00") {
			return true
		}
	}
	return false
}

func (s *stationSurvivor) observe(r StationTrialReceipt, c MLOConfig, rows map[string]string, now time.Time, out io.Writer) error {
	both := r.secured(c, rows)
	if s.expected == "" {
		if !both {
			return errors.New("two-link secured association lost")
		}
		return nil
	}
	var survivor, partner TrialMember
	for _, m := range r.Members {
		if foreignTrialStatus(m, r.SSID, rows[m.Name]) {
			return fmt.Errorf("foreign status on trial member %s", m.Name)
		}
		if m.Name == s.expected {
			survivor = m
		} else {
			partner = m
		}
	}

	phase := "both_members_reported"
	if both {
		s.unknownSince = time.Time{}
	} else {
		row := rows[survivor.Name]
		auth := statusComplete(row) && statusField(row, "ssid") == r.SSID && statusField(row, "address") == survivor.MAC &&
			statusField(row, "bssid") == survivor.BSSID && statusField(row, "freq") == strconv.Itoa(survivor.Frequency) &&
			statusField(row, "key_mgmt") == "SAE" && statusField(row, "pairwise_cipher") == "CCMP"
		if !auth {
			phase = "expected_survivor_unconfirmed"
			if s.unknownSince.IsZero() {
				s.unknownSince = now
			}
			if now.Sub(s.unknownSince) >= survivorReadbackGrace {
				return errors.New("expected survivor lacked fresh authenticated status for two seconds")
			}
		} else {
			s.unknownSince = time.Time{}
			other := rows[partner.Name]
			switch state := statusField(other, "wpa_state"); {
			case other == "" || other == "FAIL":
				phase = "survivor_authenticated_partner_status_unavailable"
			case state == "DISCONNECTED" || state == "INACTIVE" || state == "INTERFACE_DISABLED":
				phase = "survivor_authenticated_partner_inactive"
			case state == "ASSOCIATED" && statusField(other, "freq") == "0":
				phase = "survivor_authenticated_partner_zero_frequency"
			case state == "ASSOCIATED":
				phase = "survivor_authenticated_partner_partial_status"
			case statusReconnecting(other):
				phase = "survivor_authenticated_partner_rejoining"
			default:
				return errors.New("unrecognized partner state prevents survivor observation")
			}
		}
	}
	if phase != s.phase {
		fmt.Fprintf(out, "mlo_observation=%s utc=%s survivor=%s partner=%s\n", phase, now.UTC().Format(time.RFC3339Nano), survivor.Name, partner.Name)
		s.phase = phase
	}
	return nil
}

// The observation deadline cannot convert an outstanding unknown state to a pass.
func (s stationSurvivor) finish(confirmed bool) error {
	if !confirmed {
		return errors.New("both secured members never verified")
	}
	if !s.unknownSince.IsZero() {
		return errors.New("expected survivor remained unconfirmed at observation deadline")
	}
	return nil
}
