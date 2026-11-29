// The AP trial runs on an already operating, separate 6 GHz radio. It uses
// a fresh socket-owned VIF and an isolated foreground hostapd process.
package main

import (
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
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"wantasticmesh/internal/nl80211"
)

func apRead(prog string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, prog, args...).Output()
	return string(data), err
}
func apFields(raw string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(l, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

type apRadio struct {
	Freq, Channel, Center, Beacon, Class int
	BSSID                                string
}

func stockAP() (apRadio, error) {
	var r apRadio
	ap, err := phy("ath3")
	if err != nil {
		return r, err
	}
	bh, err := phy("wmbh0")
	if err != nil || bh == ap {
		return r, errors.New("spare radio mismatch")
	}
	status, err := apRead("hostapd_cli", "-p", "/var/run/hostapd-wifi3", "-i", "ath3", "status")
	if err != nil {
		return r, err
	}
	m := apFields(status)
	info, err := apRead("iw", "dev", "ath3", "info")
	if err != nil {
		return r, err
	}
	if m["state"] != "ENABLED" || m["num_sta[0]"] != "0" || m["ieee80211be"] != "1" || m["ieee80211ax"] != "1" {
		return r, errors.New("stock BSS unavailable or occupied")
	}
	r.Channel, _ = strconv.Atoi(m["channel"])
	r.Freq, _ = strconv.Atoi(m["freq"])
	r.Center, _ = strconv.Atoi(m["eht_oper_centr_freq_seg0_idx"])
	r.Beacon, _ = strconv.Atoi(m["beacon_int"])
	r.BSSID = m["bssid[0]"]
	width := 0
	for _, w := range []int{20, 40, 80, 160, 320} {
		if strings.Contains(info, fmt.Sprintf("width: %d MHz,", w)) {
			width = w
		}
	}
	r.Class = map[int]int{20: 131, 40: 132, 80: 133, 160: 134, 320: 137}[width]
	if r.Class == 0 || r.Channel < 1 || r.Channel > 233 || r.Channel%4 != 1 || r.Freq != 5950+5*r.Channel || r.Center < 1 || r.Center > 233 || r.Beacon < 15 || r.Beacon > 65535 || !strings.Contains(info, fmt.Sprintf("center1: %d MHz", 5950+5*r.Center)) || r.BSSID == "" {
		return r, errors.New("stock radio readbacks disagree")
	}
	return r, nil
}
func trialConfig(r apRadio, name, ssid, ctrl, key string) string {
	return fmt.Sprintf("interface=%s\ndriver=nl80211\nctrl_interface=%s\nssid=%s\nhw_mode=a\nchannel=%d\nop_class=%d\neht_oper_centr_freq_seg0_idx=%d\nbeacon_int=%d\nieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\nwmm_enabled=1\nwpa=2\nwpa_key_mgmt=SAE\nsae_password=%s\nsae_pwe=1\nieee80211w=2\nrsn_pairwise=CCMP\n", name, ctrl, ssid, r.Channel, r.Class, r.Center, r.Beacon, key)
}
func apFallback() error {
	route, err := apRead("ip", "-4", "route", "get", "10.98.98.2", "from", "10.98.98.1")
	if err != nil || !strings.Contains(" "+route+" ", " dev br-lan ") {
		return errors.New("fallback route changed")
	}
	_, err = apRead("ping", "-I", "10.98.98.1", "-c", "1", "-W", "1", "10.98.98.2")
	return err
}
func heldAP(name string, n int) error {
	s, err := nl80211.Open()
	if err != nil {
		return err
	}
	defer s.Close()
	it, mac, err := s.NewOwnedInterface(n, name, mode(name))
	if err != nil {
		return err
	}
	if err = json.NewEncoder(os.Stdout).Encode(fromReply(it, mac)); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, os.Stdin)
	return err
}
func runAPTrial(transmit bool, saeFile string) (err error) {
	r, err := stockAP()
	if err != nil {
		return err
	}
	if err = apFallback(); err != nil {
		return err
	}
	if !transmit {
		fmt.Printf("stock_frequency=%d op_class=%d beacon=%d center=%d fallback=reachable\n", r.Freq, r.Class, r.Beacon, r.Center)
		return nil
	}
	defer func() {
		after, e := stockAP()
		if e != nil || after != r {
			err = errors.Join(err, errors.New("stock AP failed post-trial readback"))
		}
		if e = apFallback(); e != nil {
			err = errors.Join(err, fmt.Errorf("post-trial fallback: %w", e))
		}
	}()
	dir, err := os.MkdirTemp("/tmp", "wmesh-bss-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var seed [32]byte
	if _, err = rand.Read(seed[:]); err != nil {
		return err
	}
	name := "cap" + hex.EncodeToString(seed[:4]) + "1"
	ssid := "camesh-trial-" + hex.EncodeToString(seed[4:8])
	ctrl := filepath.Join(dir, "ctrl")
	var secret [32]byte
	var key string
	if saeFile != "" {
		if !strings.HasPrefix(filepath.Clean(saeFile), "/tmp/") {
			return errors.New("need private tmpfs SAE path")
		}
		fi, e := os.Lstat(saeFile)
		if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
			return errors.New("SAE file must be private and root-owned")
		}
		raw, e := os.ReadFile(saeFile)
		if e != nil {
			return e
		}
		key = strings.TrimSpace(string(raw))
		clear(raw)
		if len(key) != 48 || !regexp.MustCompile("^[a-f0-9]+$").MatchString(key) {
			return errors.New("invalid trial key format")
		}
		ssid = "camesh-trial-local"
	} else {
		if _, err = rand.Read(secret[:]); err != nil {
			return err
		}
		key = hex.EncodeToString(secret[:])
	}
	config := filepath.Join(dir, "hostapd.conf")
	if err = os.WriteFile(config, []byte(trialConfig(r, name, ssid, ctrl, key)), 0600); err != nil {
		return err
	}
	n, err := phy("ath3")
	if err != nil {
		return err
	}
	if _, e := current(name); !errors.Is(e, os.ErrNotExist) {
		return errors.New("AP name in use")
	}
	l, err := nl80211.OpenEventListener("config")
	if err != nil {
		return err
	}
	defer l.Close()
	hold := exec.Command(os.Args[0], "ap-holder", name, strconv.Itoa(n))
	hold.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	ack, err := hold.StdoutPipe()
	if err != nil {
		return err
	}
	pipe, err := hold.StdinPipe()
	if err != nil {
		return err
	}
	if err = hold.Start(); err != nil {
		return err
	}
	var owner identity
	defer func() {
		pipe.Close()
		e := hold.Wait()
		if e != nil {
			err = errors.Join(err, e)
		}
		if owner.Ifindex != 0 {
			time.Sleep(300 * time.Millisecond)
			if e := restore(owner, current, nl80211.DeleteInterface, ""); e != nil {
				err = errors.Join(err, e)
			}
		}
	}()
	evt, e := monitor(l, name, n)
	if e != nil {
		return e
	}
	owner = evt
	var got identity
	if e = json.NewDecoder(ack).Decode(&got); e != nil || got != evt {
		return errors.New("AP creation receipt mismatch")
	}
	live, e := current(name)
	if e != nil || live != evt {
		return errors.New("sysfs AP receipt mismatch")
	}
	links, e := net.Interfaces()
	if e != nil {
		return e
	}
	for _, link := range links {
		if link.Index != live.Ifindex && link.HardwareAddr.String() == live.MAC {
			return errors.New("duplicate BSSID")
		}
	}
	if _, e = os.Lstat("/sys/class/net/" + name + "/master"); !errors.Is(e, os.ErrNotExist) {
		return errors.New("AP is attached")
	}
	logName := filepath.Join(dir, "startup.log")
	logFile, e := os.OpenFile(logName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer logFile.Close()
	daemon := exec.Command("hostapd", config)
	daemon.Stdout, daemon.Stderr = logFile, logFile
	daemon.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if e = daemon.Start(); e != nil {
		return e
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
	for i := 0; i < 7; i++ {
		time.Sleep(250 * time.Millisecond)
		if s, e := stockAP(); e != nil || s != r {
			return errors.New("stock radio state changed")
		}
		if e := apFallback(); e != nil {
			return fmt.Errorf("backhaul probe: %w", e)
		}
		select {
		case de := <-done:
			done <- de
			raw, _ := os.ReadFile(logName)
			for _, reason := range []string{"Could not configure driver mode", "Failed to set beacon parameters", "Could not set channel for kernel driver", "Hardware does not support configured channel", "Failed to initialize interface", "nl80211 driver initialization failed", "Failed to set up interface"} {
				if strings.Contains(string(raw), reason) {
					return fmt.Errorf("hostapd: %s (%v)", reason, de)
				}
			}
			return fmt.Errorf("standalone hostapd exited: %v", de)
		default:
		}
		raw, e := apRead("hostapd_cli", "-p", ctrl, "-i", name, "status")
		if e != nil {
			continue
		}
		s := apFields(raw)
		if s["state"] != "ENABLED" {
			continue
		}
		cfg, e := apRead("hostapd_cli", "-p", ctrl, "-i", name, "get_config")
		if e != nil {
			return e
		}
		v := apFields(cfg)
		if s["bssid[0]"] != got.MAC || s["freq"] != strconv.Itoa(r.Freq) || s["beacon_int"] != strconv.Itoa(r.Beacon) || v["key_mgmt"] != "SAE" || v["ssid"] != ssid || v["wpa"] != "2" {
			return errors.New("isolated BSS profile mismatch")
		}
		if _, e = os.Lstat("/sys/class/net/" + name + "/master"); !errors.Is(e, os.ErrNotExist) {
			return errors.New("hostapd attached AP to a bridge")
		}
		fmt.Printf("BSS_ENABLED iface=%s bssid=%s frequency=%d beacon=%d key_mgmt=SAE required_pmf_config=2 bridge=none\n", name, got.MAC, r.Freq, r.Beacon)
		if saeFile != "" {
			until := time.Now().Add(75 * time.Second)
			for time.Now().Before(until) {
				time.Sleep(time.Second)
				if stock, e := stockAP(); e != nil || stock != r {
					return errors.New("stock AP changed while trial active")
				}
				if e := apFallback(); e != nil {
					return errors.New("backhaul not reachable while trial active")
				}
				if _, e = os.Lstat("/sys/class/net/" + name + "/master"); !errors.Is(e, os.ErrNotExist) {
					return errors.New("trial AP acquired a bridge")
				}
				select {
				case de := <-done:
					done <- de
					return fmt.Errorf("hostapd exited during hold: %v", de)
				default:
				}
			}
		}
		return nil
	}
	return errors.New("isolated BSS did not reach ENABLED before timeout")
}
