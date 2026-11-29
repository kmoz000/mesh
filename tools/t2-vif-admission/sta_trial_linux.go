// Isolated same-channel SAE association on a socket-owned spare relay VIF.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/nl80211"
)

const testSSID = "camesh-trial-local"

func privateSAE(path string) (string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	file := os.NewFile(uintptr(fd), "trial credential")
	defer file.Close()
	var st syscall.Stat_t
	var fs syscall.Statfs_t
	if err = syscall.Fstat(fd, &st); err != nil {
		return "", err
	}
	if err = syscall.Fstatfs(fd, &fs); err != nil {
		return "", err
	}
	if fs.Type != 0x01021994 || st.Mode&(syscall.S_IFMT|0777) != syscall.S_IFREG|0600 || st.Uid != 0 || st.Nlink != 1 || st.Size != 49 {
		return "", errors.New("expected private root-owned trial credential in tmpfs")
	}
	data, err := io.ReadAll(io.LimitReader(file, 50))
	if err != nil {
		return "", err
	}
	value := strings.TrimSuffix(string(data), "\n")
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 24 {
		return "", errors.New("invalid trial credential format")
	}
	return value, nil
}

type relayRadio struct{ State, BSSID, Freq, Beacon, Channel string }

func relayBaseline(stock, socket, frequency string) (relayRadio, error) {
	var state relayRadio
	raw, err := apRead("hostapd_cli", "-p", socket, "-i", stock, "status")
	if err != nil {
		return state, err
	}
	m := apFields(raw)
	info, err := apRead("iw", "dev", stock, "info")
	if err != nil {
		return state, err
	}
	state = relayRadio{State: m["state"], BSSID: m["bssid[0]"], Freq: m["freq"], Beacon: m["beacon_int"]}
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "channel ") {
			state.Channel = strings.TrimSpace(line)
		}
	}
	if state.State != "ENABLED" || state.BSSID == "" || state.Freq != frequency || state.Beacon != "100" || m["num_sta[0]"] != "0" || state.Channel == "" {
		return state, errors.New("stock relay AP unsuitable for trial")
	}
	link, e := apRead("iw", "dev", "wmbhsta0", "link")
	if e != nil || !strings.Contains(link, "Connected to 02:03:7f:12:dd:df") || !strings.Contains(link, "freq: 6595") {
		return state, errors.New("backhaul association changed")
	}
	route, e := apRead("ip", "-4", "route", "get", "10.98.98.1", "from", "10.98.98.2")
	if e != nil || !strings.Contains(" "+route+" ", " dev wmbhsta0 ") {
		return state, errors.New("backhaul source route changed")
	}
	_, err = apRead("ping", "-I", "10.98.98.2", "-c", "1", "-W", "1", "10.98.98.1")
	return state, err
}
func staConfig(ctrl, bssid, key, frequency, suite string) string {
	return fmt.Sprintf("ctrl_interface=%s\nupdate_config=0\nsae_pwe=1\npmf=2\nfreq_list=%[5]s\nnetwork={\n ssid=\"%[2]s\"\n bssid=%[3]s\n freq_list=%[5]s\n scan_freq=%[5]s\n key_mgmt=%[6]s\n proto=RSN\n pairwise=CCMP\n group=CCMP\n ieee80211w=2\n sae_password=\"%[4]s\"\n}\n", ctrl, testSSID, bssid, key, frequency, suite)
}

func verifyCompletedStation(m map[string]string, bssid, addr, frequency, suite string) error {
	id, err := strconv.Atoi(m["id"])
	if err != nil || id < 0 || m["wpa_state"] != "COMPLETED" || m["bssid"] != bssid || m["ssid"] != testSSID ||
		m["freq"] != frequency || m["key_mgmt"] != suite || m["address"] != addr {
		return errors.New("associated station profile mismatch")
	}
	return nil
}

func stationEndpoint(name, peer string, fast bool, verify func() error) error {
	if err := apEndpointFree(); err != nil {
		return err
	}
	if _, err := apRead("ip", "-4", "addr", "add", "198.18.88.2/30", "dev", name); err != nil {
		return err
	}
	// Removing the socket-owned device also removes its ephemeral address and route.
	for _, reverse := range []bool{false, true} {
		route, err := apRead("ip", "-4", "route", "get", "198.18.88.1", "from", "198.18.88.2")
		if err != nil || !strings.Contains(route+" ", "198.18.88.1 from 198.18.88.2 dev "+name+" ") {
			return errors.New("station endpoint route mismatch")
		}
		if err := verify(); err != nil {
			return err
		}
		seconds, streams := "4", "1"
		timeout := 9 * time.Second
		if fast {
			seconds, streams = "10", "4"
			timeout = 16 * time.Second
		}
		args := []string{"-c", "198.18.88.1", "-B", "198.18.88.2", "-t", seconds, "-P", streams, "-J"}
		direction := "station_to_ap"
		if reverse {
			args = append(args, "-R")
			direction = "ap_to_station"
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		cmd := exec.CommandContext(ctx, "iperf3", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		stopSample := make(chan struct{})
		sampleDone := make(chan struct{})
		if fast {
			go func() {
				defer close(sampleDone)
				tick := time.NewTicker(2 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-stopSample:
						return
					case <-tick.C:
						dump, e := apRead("iw", "dev", name, "station", "get", peer)
						if e != nil {
							continue
						}
						for _, line := range strings.Split(dump, "\n") {
							line = strings.TrimSpace(line)
							for _, key := range []string{"rx bitrate:", "tx bitrate:", "rx bytes:", "tx bytes:", "tx retries:", "tx failed:", "signal:"} {
								if strings.HasPrefix(line, key) {
									fmt.Printf("RADIO direction=%s %s\n", direction, line)
									break
								}
							}
						}
					}
				}
			}()
		}
		fmt.Printf("TCP_START direction=%s argv=%s\n", direction, strings.Join(append([]string{"iperf3"}, args...), " "))
		data, err := cmd.Output()
		close(stopSample)
		if fast {
			<-sampleDone
		}
		cancel()
		if err != nil {
			return fmt.Errorf("iperf3 %s: %w", direction, err)
		}
		var result struct {
			Start struct {
				TestStart struct {
					Protocol      string
					NumStreams    int      `json:"num_streams"`
					TargetBitrate *float64 `json:"target_bitrate"`
					Duration      int
					Reverse       int
				} `json:"test_start"`
			}
			End struct {
				Sent struct {
					Bytes       uint64
					Rate        float64 `json:"bits_per_second"`
					Retransmits int
				} `json:"sum_sent"`
				Received struct {
					Bytes uint64
					Rate  float64 `json:"bits_per_second"`
				} `json:"sum_received"`
			}
		}
		if err := json.Unmarshal(data, &result); err != nil || result.End.Received.Bytes == 0 || result.End.Received.Rate <= 0 {
			return errors.New("missing iperf3 receiver result")
		}
		if fast {
			pacing := "absent"
			if rate := result.Start.TestStart.TargetBitrate; rate != nil {
				pacing = strconv.FormatFloat(*rate, 'f', 0, 64)
			}
			fmt.Printf("TCP_JSON direction=%s protocol=%s num_streams=%d duration=%d reverse=%d target_bitrate=%s sent_bytes=%d sender_mbps=%.3f retransmits=%d\n", direction, result.Start.TestStart.Protocol, result.Start.TestStart.NumStreams, result.Start.TestStart.Duration, result.Start.TestStart.Reverse, pacing, result.End.Sent.Bytes, result.End.Sent.Rate/1e6, result.End.Sent.Retransmits)
		}
		fmt.Printf("TCP_RECEIVER direction=%s bytes=%d mbit_per_second=%.3f\n", direction, result.End.Received.Bytes, result.End.Received.Rate/1e6)
	}
	return verify()
}

// Supply a second owned BSSID and private bridge address for a controlled handoff.
func stationTrialMain(args []string, profile string) (err error) {
	lowerBand := profile == "station-trial24"
	fiveGHz := profile == "station-trial5"
	controlledReconnect := len(args) == 6 && args[5] == "reconnect"
	ft := len(args) == 6 && args[5] == "ft"
	mdid := ""
	ftDS := len(args) == 7 && args[5] == "ft_ds"
	if ftDS {
		md, err := hex.DecodeString(args[6])
		if err != nil || len(md) != 2 {
			return errors.New("invalid over-DS mobility domain")
		}
		mdid = strings.ToLower(args[6])
		ft = true
	}
	suite := "SAE"
	if ft {
		suite = "FT-SAE"
	}
	if len(args) != 3 && !(lowerBand && (len(args) == 5 || controlledReconnect || ft)) {
		return errors.New("station-trial[24] BSSID PRIVATE_STATION_MAC TMPFS_KEY_FILE [SECOND_BSSID BRIDGE_MAC [reconnect|ft|ft_ds MDID]]")
	}
	bssid, err := net.ParseMAC(args[0])
	if err != nil || len(bssid) != 6 || bssid[0]&1 != 0 || bssid.String() != args[0] {
		return errors.New("invalid AP BSSID")
	}
	target, err := net.ParseMAC(args[1])
	if err != nil || len(target) != 6 || target[0]&3 != 2 || target.String() != args[1] || args[0] == args[1] {
		return errors.New("invalid temporary station MAC")
	}
	key, err := privateSAE(args[2])
	if err != nil {
		return err
	}
	stock, socket, frequency := "ath3", "/var/run/hostapd-wifi3", "5955"
	if lowerBand {
		stock, socket, frequency = "ath0", "/var/run/hostapd-wifi0", "2417"
	}
	if fiveGHz {
		stock, socket, frequency = "ath1", "/var/run/hostapd-wifi1", "5745"
	}
	initial, err := relayBaseline(stock, socket, frequency)
	if err != nil {
		return err
	}
	if fiveGHz && initial.Channel != "channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz" {
		return errors.New("relay 5 GHz width/center mismatch")
	}
	if len(args) >= 5 {
		second, e := net.ParseMAC(args[3])
		bridge, e2 := net.ParseMAC(args[4])
		if e != nil || e2 != nil || len(second) != 6 || len(bridge) != 6 || second[0]&1 != 0 || bridge[0]&1 != 0 || second.String() != args[3] || bridge.String() != args[4] || second.String() == args[0] || second.String() == initial.BSSID || second.String() == args[1] {
			return errors.New("invalid second BSSID or endpoint MAC")
		}
	}
	if initial.BSSID == args[0] {
		return errors.New("refusing stock BSSID")
	}
	stockLinks, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, link := range stockLinks {
		if link.HardwareAddr.String() == target.String() {
			return errors.New("station MAC in use")
		}
	}
	n, err := phy(stock)
	if err != nil {
		return err
	}
	bh, err := phy("wmbhsta0")
	if err != nil || n == bh {
		return errors.New("spare PHY unavailable")
	}
	var seed [4]byte
	if _, err = rand.Read(seed[:]); err != nil {
		return err
	}
	name := "csta"
	for _, b := range seed {
		name += string([]byte{'a' + b>>4, 'a' + b&15})
	}
	name += "1"
	if _, err := current(name); !errors.Is(err, os.ErrNotExist) {
		return errors.New("trial name unavailable")
	}
	l, err := nl80211.OpenEventListener("config")
	if err != nil {
		return err
	}
	defer l.Close()
	holder := exec.Command(os.Args[0], "ap-holder", name, strconv.Itoa(n))
	holder.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	ack, err := holder.StdoutPipe()
	if err != nil {
		return err
	}
	pipe, err := holder.StdinPipe()
	if err != nil {
		return err
	}
	if err = holder.Start(); err != nil {
		return err
	}
	var owner identity
	defer func() {
		pipe.Close()
		err = errors.Join(err, holder.Wait())
		if owner.Ifindex > 0 {
			time.Sleep(300 * time.Millisecond)
			err = errors.Join(err, restore(owner, current, nl80211.DeleteInterface, target.String()))
		}
	}()
	evt, e := monitor(l, name, n)
	if e != nil {
		return e
	}
	owner = evt
	var reply identity
	if e = json.NewDecoder(ack).Decode(&reply); e != nil || reply != owner {
		return errors.New("station creation receipt mismatch")
	}
	live, e := current(name)
	if e != nil || live != owner {
		return errors.New("station sysfs identity mismatch")
	}
	nic, e := net.InterfaceByIndex(owner.Ifindex)
	if e != nil || nic.Flags&net.FlagUp != 0 {
		return errors.New("station must be down")
	}
	if e = changeMAC(owner.Ifindex, target); e != nil {
		return e
	}
	want := owner
	want.MAC = target.String()
	live, e = current(name)
	if e != nil || live != want {
		return errors.New("unique MAC readback failed")
	}
	if _, e = os.Lstat("/sys/class/net/" + name + "/master"); !errors.Is(e, os.ErrNotExist) {
		return errors.New("station attached to bridge")
	}
	dir, e := os.MkdirTemp("/tmp", "camesh-sta-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	ctrl := filepath.Join(dir, "ctrl")
	config := filepath.Join(dir, "station.conf")
	if e = os.WriteFile(config, []byte(staConfig(ctrl, args[0], key, frequency, suite)), 0600); e != nil {
		return e
	}
	daemon := exec.Command("wpa_supplicant", "-Dnl80211", "-i", name, "-c", config)
	daemon.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if ftDS {
		daemon.Args = append(daemon.Args, "-d")
		trace, e := daemon.StdoutPipe()
		if e != nil {
			return e
		}
		go func() {
			scanner := bufio.NewScanner(trace)
			seen := map[string]bool{}
			for scanner.Scan() {
				line := scanner.Text()
				for _, marker := range []string{"FT: Request", "FT: Response", "FT: Action Response", "FT: Over-the-DS", "FT: Failed", "FT: No valid", "FT: Invalid", "FT: Reassociation", "FT: Starting", "FT: RRB"} {
					if !seen[marker] && strings.Contains(line, marker) {
						seen[marker] = true
						fmt.Printf("SUPPLICANT_FT marker=%q\n", marker)
					}
				}
			}
		}()
	}
	if err = daemon.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- daemon.Wait() }()
	defer func() {
		daemon.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(time.Second):
			daemon.Process.Kill()
			<-done
		}
	}()
	last := "unavailable"
	for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
		time.Sleep(300 * time.Millisecond)
		if state, e := relayBaseline(stock, socket, frequency); e != nil || state != initial {
			return errors.New("production relay radio or fallback changed")
		}
		select {
		case e := <-done:
			done <- e
			return fmt.Errorf("isolated supplicant exited: %v", e)
		default:
		}
		raw, e := apRead("wpa_cli", "-p", ctrl, "-i", name, "status")
		if e != nil {
			continue
		}
		m := apFields(raw)
		last = m["wpa_state"]
		if last != "COMPLETED" {
			continue
		}
		if e := verifyCompletedStation(m, args[0], target.String(), frequency, suite); e != nil {
			return e
		}
		pmf, e := apRead("wpa_cli", "-p", ctrl, "-i", name, "get_network", m["id"], "ieee80211w")
		if e != nil || strings.TrimSpace(pmf) != "2" {
			return errors.New("PMF readback failed")
		}
		fmt.Printf("STA_COMPLETED iface=%s ifindex=%d station_mac=%s bssid=%s frequency=%s pmf_required=true key_mgmt=%s\n", name, owner.Ifindex, target, args[0], frequency, suite)
		if len(args) >= 5 {
			return roamTrial(name, ctrl, args[0], args[3], args[4], target.String(), m["id"], suite, mdid, controlledReconnect, func() error {
				live, e := current(name)
				if e != nil || live != want {
					return errors.New("station ownership changed")
				}
				now, e := relayBaseline(stock, socket, frequency)
				if e != nil || now != initial {
					return errors.New("stock AP or backhaul changed")
				}
				return nil
			})
		}
		return stationEndpoint(name, args[0], fiveGHz, func() error {
			currentOwner, e := current(name)
			if e != nil || currentOwner != want {
				return errors.New("station identity changed")
			}
			now, e := relayBaseline(stock, socket, frequency)
			if e != nil || now != initial {
				return errors.New("stock AP or backhaul changed")
			}
			status, e := apRead("wpa_cli", "-p", ctrl, "-i", name, "status")
			if e != nil {
				return e
			}
			return verifyCompletedStation(apFields(status), args[0], target.String(), frequency, suite)
		})
	}
	return fmt.Errorf("association deadline; last wpa_state=%q", last)
}
