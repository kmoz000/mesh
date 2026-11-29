// Isolated same-channel SAE association on a socket-owned spare relay VIF.
package main

import (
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

func relayBaseline() (relayRadio, error) {
	var state relayRadio
	raw, err := apRead("hostapd_cli", "-p", "/var/run/hostapd-wifi3", "-i", "ath3", "status")
	if err != nil {
		return state, err
	}
	m := apFields(raw)
	info, err := apRead("iw", "dev", "ath3", "info")
	if err != nil {
		return state, err
	}
	state = relayRadio{State: m["state"], BSSID: m["bssid[0]"], Freq: m["freq"], Beacon: m["beacon_int"]}
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "channel ") {
			state.Channel = strings.TrimSpace(line)
		}
	}
	if state.State != "ENABLED" || state.BSSID == "" || state.Freq != "5955" || state.Beacon != "100" || m["num_sta[0]"] != "0" || state.Channel == "" {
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
func staConfig(ctrl, bssid, key string) string {
	return fmt.Sprintf("ctrl_interface=%s\nupdate_config=0\nsae_pwe=1\npmf=2\nfreq_list=5955\nnetwork={\n ssid=\"%s\"\n bssid=%s\n freq_list=5955\n scan_freq=5955\n key_mgmt=SAE\n proto=RSN\n pairwise=CCMP\n group=CCMP\n ieee80211w=2\n sae_password=\"%s\"\n}\n", ctrl, testSSID, bssid, key)
}

func verifyCompletedStation(m map[string]string, bssid, addr string) error {
	id, err := strconv.Atoi(m["id"])
	if err != nil || id < 0 || m["wpa_state"] != "COMPLETED" || m["bssid"] != bssid || m["ssid"] != testSSID ||
		m["freq"] != "5955" || m["key_mgmt"] != "SAE" || m["address"] != addr {
		return errors.New("associated station profile mismatch")
	}
	return nil
}

// Arguments contain only the intended test AP, local address and credential path.
func stationTrialMain(args []string) (err error) {
	if len(args) != 3 {
		return errors.New("station-trial BSSID PRIVATE_STATION_MAC TMPFS_KEY_FILE")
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
	initial, err := relayBaseline()
	if err != nil {
		return err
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
	n, err := phy("ath3")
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
	if e = os.WriteFile(config, []byte(staConfig(ctrl, args[0], key)), 0600); e != nil {
		return e
	}
	daemon := exec.Command("wpa_supplicant", "-Dnl80211", "-i", name, "-c", config)
	daemon.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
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
		if state, e := relayBaseline(); e != nil || state != initial {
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
		if e := verifyCompletedStation(m, args[0], target.String()); e != nil {
			return e
		}
		pmf, e := apRead("wpa_cli", "-p", ctrl, "-i", name, "get_network", m["id"], "ieee80211w")
		if e != nil || strings.TrimSpace(pmf) != "2" {
			return errors.New("PMF readback failed")
		}
		fmt.Printf("STA_COMPLETED iface=%s ifindex=%d station_mac=%s bssid=%s frequency=5955 pmf_required=true key_mgmt=SAE\n", name, owner.Ifindex, target, args[0])
		return nil
	}
	return fmt.Errorf("association deadline; last wpa_state=%q", last)
}
