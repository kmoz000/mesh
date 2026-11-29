//go:build linux

package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/steering"
)

// runClientRoam issues a single operator-directed, non-imminent suggestion.
// hostapd owns the protected management association and the neighbor database.
func runClientRoam(args []string) error {
	fs := flag.NewFlagSet("client-roam", flag.ContinueOnError)
	socket := fs.String("socket", "", "source AP hostapd socket")
	client := fs.String("station", "", "associated client MAC")
	gain := fs.Int("min-gain-db", 0, "invite only after fresh passive client measurements show this gain in dB (1..110); zero sends the explicit invitation")
	to := fs.String("target", "", "optional BSSID in the source AP neighbor database; omit to select by measured gain")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sta, dest := parseMAC(*client), parseMAC(*to)
	if fs.NArg() != 0 || (*to != "" && dest == ([6]byte{})) {
		return errors.New("invalid client-roam arguments")
	}
	_, err := evaluateClientRoam(*socket, sta, dest, *gain, os.Stdout)
	return err
}

func evaluateClientRoam(socket string, sta, dest [6]byte, minGainDB int, out io.Writer) (bool, error) {
	if os.Geteuid() != 0 || minGainDB < 0 || minGainDB > 110 || !filepath.IsAbs(socket) || sta == ([6]byte{}) ||
		sta[0]&1 != 0 || dest[0]&1 != 0 || sta == dest || (dest == ([6]byte{}) && minGainDB == 0) {
		return false, errors.New("requires root, source AP socket, unicast client, and either a target or positive minimum gain")
	}
	st, err := os.Lstat(socket)
	if err != nil || st.Mode()&os.ModeSocket == 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return false, errors.New("source AP control socket must be root owned")
	}
	iface, err := net.InterfaceByName(filepath.Base(socket))
	if err != nil {
		return false, err
	}
	conn, err := hostapd.Open(socket)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	const timeout = 500 * time.Millisecond
	status, err := conn.Request("STATUS", timeout)
	if err != nil {
		return false, err
	}
	config, err := conn.Request("GET_CONFIG", timeout)
	if err != nil {
		return false, err
	}
	ap, err := hostapd.ParseAPIdentity(status, config, time.Now())
	if err != nil || !bytes.Equal(iface.HardwareAddr, ap.BSSID[:]) || ap.BSSID == dest || ap.BSSID == sta || ap.AKM == "" ||
		!strings.Contains("\n"+status+"\n", "\nstate=ENABLED\n") {
		return false, errors.New("source BSS identity unavailable or target is already current")
	}
	table, err := conn.Request("SHOW_NEIGHBOR", timeout)
	if err != nil {
		return false, err
	}
	live, err := conn.Request("STA "+steering.MACString(sta), timeout)
	if err != nil {
		return false, err
	}
	if !protectedClientForRoam(sta, live) || !clientSupportsBTM(live) {
		return false, errors.New("station lacks protected authorization or advertised BTM support on source AP")
	}
	var target steering.Target
	if minGainDB == 0 {
		target, err = steering.ConfiguredNeighbor(table, ap.SSID, dest)
		if err != nil {
			return false, err
		}
	} else {
		candidates := []steering.Target{}
		if dest != ([6]byte{}) {
			candidate, e := steering.ConfiguredNeighbor(table, ap.SSID, dest)
			if e != nil {
				return false, e
			}
			candidates = append(candidates, candidate)
		} else {
			candidates = roamCandidates(table, ap, sta, time.Now())
		}
		if len(candidates) == 0 {
			return false, errors.New("no eligible configured neighbor")
		}
		self, err := steering.ConfiguredNeighbor(table, ap.SSID, ap.BSSID)
		if err != nil {
			return false, err
		}
		if err := conn.Attach(timeout); err != nil {
			return false, err
		}
		observations := make([]steering.BSSObservation, 0, len(candidates))
		for _, candidate := range candidates {
			value, e := steering.MeasureClientRCPI(conn, sta, candidate)
			if e == nil {
				observations = append(observations, steering.BSSObservation{Target: candidate, SSID: ap.SSID, AKM: ap.AKM, SeenAt: time.Now(), Score: int32(value), Reachable: true})
			} else if dest != ([6]byte{}) {
				return false, fmt.Errorf("target BSS measurement: %w", e)
			}
		}
		if len(observations) == 0 {
			return false, errors.New("no configured target returned a client beacon measurement")
		}
		current, err := steering.MeasureClientRCPI(conn, sta, self)
		if err != nil {
			return false, fmt.Errorf("serving BSS measurement: %w", err)
		}
		// All scores come from this station, in identical half-dB RCPI units.
		policy := steering.CandidatePolicy{CurrentBSSID: ap.BSSID, SSID: ap.SSID, AKM: ap.AKM, HaveScore: true, CurrentScore: int32(current), MinGain: int32(2 * minGainDB), MaxAge: 5 * time.Second}
		var found bool
		target, found = steering.BestCandidate(time.Now(), policy, observations)
		if !found {
			fmt.Fprintf(out, "decision=hold source_rcpi=%d measured_candidates=%d min_gain_db=%d\n", current, len(observations), minGainDB)
			return false, nil
		}
		dest = target.BSSID
		// The client may roam away during a measurement. Recheck ownership
		// and the configured neighbor before issuing the invitation.
		again, err := conn.Request("SHOW_NEIGHBOR", timeout)
		if err != nil {
			return false, err
		}
		confirmed, err := steering.ConfiguredNeighbor(again, ap.SSID, dest)
		if err != nil || confirmed != target {
			return false, errors.New("target changed during client measurement")
		}
		live, err = conn.Request("STA "+steering.MACString(sta), timeout)
		if err != nil || !protectedClientForRoam(sta, live) || !clientSupportsBTM(live) {
			return false, errors.New("protected client moved during measurement")
		}
		for _, o := range observations {
			if o.Target == target {
				fmt.Fprintf(out, "decision=invite source_rcpi=%d target_rcpi=%d min_gain_db=%d\n", current, o.Score, minGainDB)
				break
			}
		}
	}
	req := steering.Request{StaMAC: sta, Targets: []steering.Target{target}, Preferred: true, Abridged: true}
	if err := steering.Steer(conn, req); err != nil {
		return false, err
	}
	fmt.Fprintf(out, "hostapd_accepted=true source=%s station=%s target=%s\n", steering.MACString(ap.BSSID), steering.MACString(sta), steering.MACString(dest))
	return true, nil
}

// Sample at most three neighbors per pass. A rotating sorted window lets a busy
// ESS cover additional candidates without an unbounded client scan.
func roamCandidates(table string, ap hostapd.APIdentity, sta [6]byte, now time.Time) []steering.Target {
	var candidates []steering.Target
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		mac := parseMAC(fields[0])
		if mac == ([6]byte{}) || mac == ap.BSSID || mac == sta {
			continue
		}
		if target, err := steering.ConfiguredNeighbor(table, ap.SSID, mac); err == nil {
			candidates = append(candidates, target)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return bytes.Compare(candidates[i].BSSID[:], candidates[j].BSSID[:]) < 0 })
	const batch = 3
	if len(candidates) <= batch {
		return candidates
	}
	start := int((now.Unix() / 30) % int64(len(candidates)))
	return append(append([]steering.Target(nil), candidates[start:]...), candidates[:start]...)[:batch]
}

func protectedClientForRoam(sta [6]byte, reply string) bool {
	lines := strings.Split(strings.TrimSpace(reply), "\n")
	if len(lines) < 2 || !strings.EqualFold(lines[0], steering.MACString(sta)) {
		return false
	}
	var flags string
	for _, line := range lines[1:] {
		if value, ok := strings.CutPrefix(line, "flags="); ok {
			if flags != "" || value == "" {
				return false
			}
			flags = value
		}
	}
	return strings.Contains(flags, "[AUTH]") && strings.Contains(flags, "[ASSOC]") && strings.Contains(flags, "[AUTHORIZED]") && strings.Contains(flags, "[MFP]") && !strings.Contains(flags, "[WDS]")
}

// BSS Transition is bit 19 in the station's Extended Capabilities element.
func clientSupportsBTM(reply string) bool {
	seen := false
	for _, line := range strings.Split(reply, "\n") {
		if value, ok := strings.CutPrefix(line, "ext_capab="); ok {
			bits, err := hex.DecodeString(value)
			if seen || err != nil || len(bits) < 3 || bits[2]&0x08 == 0 {
				return false
			}
			seen = true
		}
	}
	return seen
}
