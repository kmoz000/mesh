// The AP trial runs on an already operating radio separate from the backhaul. It uses
// a fresh socket-owned VIF and an isolated foreground hostapd process.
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

func stockAP(stock string) (apRadio, error) {
	var r apRadio
	if stock != "ath3" && stock != "ath0" && stock != "ath1" {
		return r, errors.New("unknown trial stock interface")
	}
	ap, err := phy(stock)
	if err != nil {
		return r, err
	}
	bh, err := phy("wmbh0")
	if err != nil || bh == ap {
		return r, errors.New("spare radio mismatch")
	}
	status, err := apRead("hostapd_cli", "-p", "/var/run/hostapd-wifi"+stock[3:], "-i", stock, "status")
	if err != nil {
		return r, err
	}
	m := apFields(status)
	info, err := apRead("iw", "dev", stock, "info")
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
	if stock == "ath0" {
		if width != 20 || r.Channel < 1 || r.Channel > 13 || r.Freq != 2407+5*r.Channel || !strings.Contains(info, fmt.Sprintf("center1: %d MHz", r.Freq)) || r.Beacon < 15 || r.Beacon > 65535 || r.BSSID == "" {
			return r, errors.New("2.4 GHz 20 MHz profile mismatch")
		}
		r.Class = 81
		r.Center = r.Channel
		return r, nil
	}
	if stock == "ath1" {
		matching := width == 80 && r.Channel >= 149 && r.Channel <= 161 && r.Channel%4 == 1 &&
			r.Center == 155 && r.Freq == 5000+5*r.Channel &&
			strings.Contains(info, fmt.Sprintf("center1: %d MHz", 5000+5*r.Center)) &&
			r.Beacon >= 15 && r.Beacon <= 65535 && r.BSSID != ""
		if !matching || m["vht_oper_chwidth"] != "1" || m["he_oper_chwidth"] != "1" || m["eht_oper_chwidth"] != "1" {
			return r, errors.New("5 GHz 80 MHz stock radio profile mismatch")
		}
		for _, iface := range []string{"ath1", "wmbh1", "wmml1"} {
			table, e := apRead("iw", "dev", iface, "station", "dump")
			if e != nil || strings.TrimSpace(table) != "" {
				return r, errors.New("5 GHz stock station table unavailable or occupied")
			}
			// This QSDK can return an empty nl80211 dump for an active peer.
			vendor, e := apRead("wlanconfig", iface, "list", "sta")
			header := strings.TrimSpace(vendor)
			if e != nil || !strings.HasPrefix(header, "ADDR ") || !strings.Contains(header, " RXNSS TXNSS ") || strings.Contains(header, "\n") {
				return r, errors.New("QSDK station table unavailable or occupied")
			}
		}
		r.Class = 128
		return r, nil
	}
	r.Class = map[int]int{20: 131, 40: 132, 80: 133, 160: 134, 320: 137}[width]
	if r.Class == 0 || r.Channel < 1 || r.Channel > 233 || r.Channel%4 != 1 || r.Freq != 5950+5*r.Channel || r.Center < 1 || r.Center > 233 || r.Beacon < 15 || r.Beacon > 65535 || !strings.Contains(info, fmt.Sprintf("center1: %d MHz", 5950+5*r.Center)) || r.BSSID == "" {
		return r, errors.New("stock radio readbacks disagree")
	}
	return r, nil
}
func trialConfig(r apRadio, name, ssid, ctrl, key string) string {
	radio := fmt.Sprintf("hw_mode=a\nieee80211ac=1\neht_oper_centr_freq_seg0_idx=%d\n", r.Center)
	if r.Class == 81 {
		radio = "hw_mode=g\n"
	}
	if r.Class == 128 {
		secondary := "-"
		if r.Channel == r.Center-6 || r.Channel == r.Center+2 {
			secondary = "+"
		}
		radio = fmt.Sprintf("hw_mode=a\nieee80211ac=1\nht_capab=[HT40%s]\nvht_oper_chwidth=1\nvht_oper_centr_freq_seg0_idx=%d\nhe_oper_chwidth=1\nhe_oper_centr_freq_seg0_idx=%d\neht_oper_chwidth=1\neht_oper_centr_freq_seg0_idx=%d\n", secondary, r.Center, r.Center, r.Center)
	}
	return fmt.Sprintf("interface=%s\ndriver=nl80211\nctrl_interface=%s\nssid=%s\n%schannel=%d\nop_class=%d\nbeacon_int=%d\nieee80211n=1\nieee80211ax=1\nieee80211be=1\nwmm_enabled=1\nwpa=2\nwpa_key_mgmt=SAE\nsae_password=%s\nsae_pwe=1\nieee80211w=2\nrsn_pairwise=CCMP\n", name, ctrl, ssid, radio, r.Channel, r.Class, r.Beacon, key)
}
func apFallback() error {
	route, err := apRead("ip", "-4", "route", "get", "10.98.98.2", "from", "10.98.98.1")
	if err != nil || !strings.Contains(" "+route+" ", " dev br-lan ") {
		return errors.New("fallback route changed")
	}
	_, err = apRead("ping", "-I", "10.98.98.1", "-c", "1", "-W", "1", "10.98.98.2")
	return err
}
func apEndpointFree() error {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	host := net.ParseIP("198.18.88.1")
	for _, a := range all {
		_, block, e := net.ParseCIDR(a.String())
		if e == nil && block.Contains(host) {
			return errors.New("test prefix overlaps local interface")
		}
	}
	out, err := apRead("ip", "-4", "route", "show", "table", "all")
	if err != nil {
		return err
	}
	_, testnet, _ := net.ParseCIDR("198.18.88.0/29")
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		dst := f[0]
		if len(f) > 1 && (dst == "local" || dst == "broadcast" || dst == "blackhole" || dst == "unreachable" || dst == "throw" || dst == "prohibit") {
			dst = f[1]
		}
		if dst == "default" || dst == "0.0.0.0/0" {
			continue
		}
		if ip, block, e := net.ParseCIDR(dst); e == nil {
			if block.Contains(host) || testnet.Contains(ip) {
				return errors.New("test prefix overlaps route")
			}
		} else if testnet.Contains(net.ParseIP(dst)) {
			return errors.New("test host route already present")
		}
	}
	return nil
}
func endpointRoute(name string) error {
	raw, err := apRead("ip", "-4", "route", "get", "198.18.88.2", "from", "198.18.88.1")
	if err != nil || !strings.Contains(raw, "198.18.88.2 from 198.18.88.1 dev "+name+" ") {
		return errors.New("test endpoint route mismatch")
	}
	return nil
}

// Keep arbitrary driver output and credential material out of the trial receipt.
var apEventType = regexp.MustCompile(`RX_ACTION category 6 action [1-4]\b|Dropped unprotected Robust Action frame from an MFP STA|authentication: STA|FT: PMK-R1 push|AP-STA-(?:CONNECTED|DISCONNECTED)|IEEE 802\.11: (?:authenticated|associated|disassociated)|WPA: (?:pairwise key handshake completed|sending [1-4]/4 msg of 4-Way Handshake|EAPOL-Key timeout|PTKSTART: Retry limit)|(?:[Aa]uthentication frame|[Aa]ssociation [Rr]equest)|SAE: (?:Unsupported group|Confirm mismatch|Invalid)|NL80211_CMD_(?:EXTERNAL_AUTH|AUTHENTICATE|ASSOCIATE|DEAUTHENTICATE|DISASSOCIATE|NEW_STATION|DEL_STATION)\b`)
var apEventCode = regexp.MustCompile(`\b(?:status_code|reason_code|auth_alg|auth_transaction|auth_type|status|reason|group)=[0-9]{1,5}\b`)

func writeAPEvents(out io.Writer, raw io.Reader) {
	scan := bufio.NewScanner(raw)
	for scan.Scan() {
		line := scan.Text()
		if event := apEventType.FindString(line); event != "" {
			fields := append([]string{"AP_EVENT", event}, apEventCode.FindAllString(line, -1)...)
			fmt.Fprintln(out, strings.Join(fields, " "))
		}
	}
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
func checkTrialBridge(stage, bridge string) error {
	if !regexp.MustCompile(`^crb[0-9a-f]{8}$`).MatchString(bridge) {
		return errors.New("invalid trial bridge name")
	}
	owner, err := os.ReadFile(filepath.Join(stage, "bridge"))
	if err != nil {
		return err
	}
	fields := strings.Fields(string(owner))
	nic, err := net.InterfaceByName(bridge)
	if err != nil || len(fields) != 2 || fields[0] != bridge || fields[1] != nic.HardwareAddr.String() {
		return errors.New("trial bridge identity changed")
	}
	index, err := os.ReadFile(filepath.Join(stage, "bridge-index"))
	if err != nil || strings.TrimSpace(string(index)) != strconv.Itoa(nic.Index) {
		return errors.New("trial bridge ifindex changed")
	}
	return endpointRoute(bridge)
}

func runAPTrial(stock string, transmit bool, saeFile, bridge, ftRole string, btm bool) (err error) {
	native4 := stock == "ath1" && bridge != "" && ftRole == ""
	configuresBridge := ftRole != "" || native4
	r, err := stockAP(stock)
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
		after, e := stockAP(stock)
		if e != nil || after != r {
			err = errors.Join(err, errors.New("stock AP failed post-trial readback"))
		}
		if e = apFallback(); e != nil {
			err = errors.Join(err, fmt.Errorf("post-trial fallback: %w", e))
		}
	}()
	stage := filepath.Dir(os.Args[0])
	stage, err = filepath.Abs(stage)
	if err != nil {
		return err
	}
	if fi, e := os.Lstat(stage); e != nil || !strings.HasPrefix(stage, "/tmp/") || !fi.IsDir() || fi.Mode().Perm() != 0700 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("trial requires private root-owned tmpfs stage")
	}
	var stageFS syscall.Statfs_t
	if err := syscall.Statfs(stage, &stageFS); err != nil || stageFS.Type != 0x01021994 {
		return errors.New("trial staging filesystem must be tmpfs")
	}
	dir, err := os.MkdirTemp(stage, "wmesh-bss-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var seed [32]byte
	if _, err = rand.Read(seed[:]); err != nil {
		return err
	}
	var nonce strings.Builder
	for _, b := range seed[:4] {
		nonce.WriteByte('a' + b>>4)
		nonce.WriteByte('a' + b&15)
	}
	name := "cap" + nonce.String() + "1"
	if native4 {
		// The T2 WDS allocator parses the hostapd per-station name as ath%d.sta%d.
		// Acquire a fresh socket-owned AP and never adopt a pre-existing netdevice.
		name = ""
		for unit := 4; unit <= 9; unit++ {
			candidate := fmt.Sprintf("ath%d", unit)
			if _, e := os.Lstat("/sys/class/net/" + candidate); errors.Is(e, os.ErrNotExist) {
				name = candidate
				break
			}
		}
		if name == "" {
			return errors.New("no unused QSDK native WDS AP name")
		}
	}
	ssid := "camesh-trial-" + hex.EncodeToString(seed[4:8])
	ctrl := filepath.Join(dir, "ctrl")
	var secret [32]byte
	var key string
	if saeFile != "" {
		if !strings.HasPrefix(filepath.Clean(saeFile), "/tmp/") {
			return errors.New("need private tmpfs SAE path")
		}
		key, err = privateSAE(saeFile)
		if err != nil {
			return err
		}
		ssid = testSSID
	} else {
		if _, err = rand.Read(secret[:]); err != nil {
			return err
		}
		key = hex.EncodeToString(secret[:])
	}
	config := filepath.Join(dir, "hostapd.conf")
	profile := trialConfig(r, name, ssid, ctrl, key)
	if bridge != "" {
		if err := checkTrialBridge(stage, bridge); err != nil {
			return err
		}
	}
	if btm {
		profile += "bss_transition=1\nrrm_neighbor_report=1\n"
		if os.Getenv("CAMESH_TRIAL_PACKET_EAPOL") == "1" {
			profile += "driver_params=control_port=0\n"
		}
	}
	if configuresBridge {
		profile += "bridge=" + bridge + "\n"
	}
	if native4 {
		profile += "wds_sta=1\nwds_bridge=" + bridge + "\nmulti_ap=1\n"
	}
	if err = os.WriteFile(config, []byte(profile), 0600); err != nil {
		return err
	}
	n, err := phy(stock)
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
	holder := "ap-holder"
	if btm {
		holder = "btm-ap-holder"
	}
	hold := exec.Command(os.Args[0], holder, name, strconv.Itoa(n))
	hold.Stderr = os.Stderr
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
	nic, e := net.InterfaceByIndex(live.Ifindex)
	if e != nil || nic.Flags&net.FlagUp != 0 {
		return errors.New("admitted AP not administratively down")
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
	// Filter the private hostapd debug log after the child has stopped.
	defer func() {
		if strings.TrimSuffix(ftRole, "-ds") == "a" && err != nil {
			// The paired supervisor's private tmpfs stage expires independently.
			capture := filepath.Join(stage, "ft-startup-private.log")
			if os.Rename(logName, capture) == nil {
				logName = capture
			}
		}
		file, e := os.Open(logName)
		if e == nil {
			defer file.Close()
			writeAPEvents(os.Stdout, file)
		}
	}()

	configs := []string{config}
	akm := "SAE"
	if ftRole != "" {
		configs, e = pairFT(stage, ftRole, ftBSS{Config: config, BSSID: got.MAC})
		if e != nil {
			return e
		}
		akm = "FT-SAE"
	}
	var done chan error
	if len(configs) > 0 {
		daemon := exec.Command("hostapd", append([]string{"-d"}, configs...)...)
		daemon.Stdout, daemon.Stderr = logFile, logFile
		daemon.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if e = daemon.Start(); e != nil {
			return e
		}
		done = make(chan error, 1)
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
	}

	for i := 0; i < 18; i++ {
		time.Sleep(250 * time.Millisecond)
		if s, e := stockAP(stock); e != nil || s != r {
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
		if s["bssid[0]"] != got.MAC || s["freq"] != strconv.Itoa(r.Freq) || s["beacon_int"] != strconv.Itoa(r.Beacon) || v["key_mgmt"] != akm || v["ssid"] != ssid || v["wpa"] != "2" {
			return errors.New("isolated BSS profile mismatch")
		}
		master, me := os.Readlink("/sys/class/net/" + name + "/master")
		enabledBridge := "none"
		if me == nil {
			enabledBridge = filepath.Base(master)
		}
		if configuresBridge && enabledBridge != bridge || !configuresBridge && !errors.Is(me, os.ErrNotExist) {
			return errors.New("unexpected AP bridge at enablement")
		}
		if native4 {
			// QSDK enables this per-VIF switch separately from hostapd's Multi-AP profile.
			if now, e := current(name); e != nil || now != owner {
				return errors.New("native AP ownership changed")
			}
			// Both QSDK commands are shell wrappers without a shebang on these T2s.
			for _, setting := range []struct{ command, name, value string }{
				{"cfg80211tool_mesh", "map", "1"},
				{"cfg80211tool_mesh", "MapBSSType", "64"}, // Multi-AP backhaul BSS
				{"cfg80211tool", "wds", "1"},
			} {
				program := "/usr/sbin/" + setting.command
				if _, e := apRead("/bin/sh", program, name, setting.name, setting.value); e != nil {
					return fmt.Errorf("set QSDK %s on owned AP: %w", setting.name, e)
				}
				get := "get_" + setting.name
				out, e := apRead("/bin/sh", program, name, get)
				if e != nil || strings.Join(strings.Fields(out), " ") != name+" "+get+":"+setting.value {
					return fmt.Errorf("QSDK %s readback mismatch", setting.name)
				}
			}
		}
		if r.Class == 128 {
			info, e := apRead("iw", "dev", name, "info")
			segment := fmt.Sprintf("(%d MHz), width: 80 MHz, center1: %d MHz", r.Freq, 5000+5*r.Center)
			if e != nil || !strings.Contains(info, segment) {
				return errors.New("created BSS width or center readback mismatch")
			}
			fmt.Printf("BSS_RADIO iface=%s width_mhz=80 center_mhz=%d\n", name, 5000+5*r.Center)
		}
		fmt.Printf("BSS_ENABLED iface=%s bssid=%s frequency=%d beacon=%d key_mgmt=%s required_pmf_config=2 bridge=%s\n", name, got.MAC, r.Freq, r.Beacon, akm, enabledBridge)
		if saeFile != "" {
			endpoint := name
			if bridge != "" {
				if !regexp.MustCompile(`^crb[0-9a-f]{8}$`).MatchString(bridge) || stock != "ath0" && !native4 {
					return errors.New("unknown test bridge")
				}
				if e := endpointRoute(bridge); e != nil {
					return e
				}
				if enabledBridge != bridge {
					if _, e := apRead("ip", "link", "set", "dev", name, "master", bridge); e != nil {
						return fmt.Errorf("join trial bridge: %w", e)
					}
				}
				endpoint = bridge
			} else {
				if e := apEndpointFree(); e != nil {
					return e
				}
				if _, e := apRead("ip", "-4", "addr", "add", "198.18.88.1/30", "dev", name); e != nil {
					return fmt.Errorf("trial IPv4: %w", e)
				}
			}
			// The socket-owned VIF lifetime also bounds its connected route.
			if e := endpointRoute(endpoint); e != nil {
				return e
			}
			fmt.Printf("ENDPOINT iface=%s src=198.18.88.1 dst=198.18.88.2 bssid=%s device=%s\n", name, got.MAC, endpoint)
			until := time.Now().Add(75 * time.Second)
			if btm {
				until = time.Now().Add(205 * time.Second)
			}
			if native4 {
				until = time.Now().Add(225 * time.Second)
				fmt.Printf("NATIVE4 endpoint=%s iface=%s radio=phy%d wds_sta=1 multi_ap=1 vendor_wds=1 map=1 map_bss_type=64 bssid=%s\n", bridge, name, n, got.MAC)
			}
			ftPeer := strings.TrimSuffix(ftRole, "-ds") == "b"
			stopFile := filepath.Join(stage, "ft-stopping")
			if ftPeer {
				until = until.Add(5 * time.Second)
			}
			for time.Now().Before(until) {
				time.Sleep(time.Second)
				if native4 || btm {
					if _, e := os.Stat(filepath.Join(stage, "stop-native")); e == nil {
						return nil
					}
				}
				if ftPeer {
					if _, e := os.Stat(stopFile); e == nil {
						return nil
					}
					raw, e := apRead("hostapd_cli", "-p", ctrl, "-i", name, "status")
					if e != nil || apFields(raw)["state"] != "ENABLED" {
						if _, stopping := os.Stat(stopFile); stopping == nil {
							return nil
						}
						return errors.New("shared FT hostapd is unavailable")
					}
				}
				if e := endpointRoute(endpoint); e != nil {
					return e
				}
				if stock, e := stockAP(stock); e != nil || stock != r {
					return errors.New("stock AP changed while trial active")
				}
				if e := apFallback(); e != nil {
					return errors.New("backhaul not reachable while trial active")
				}
				master, me := os.Readlink("/sys/class/net/" + name + "/master")
				if bridge == "" && !errors.Is(me, os.ErrNotExist) || bridge != "" && (me != nil || filepath.Base(master) != bridge) {
					return errors.New("trial AP bridge changed")
				}
				select {
				case de := <-done:
					done <- de
					return fmt.Errorf("hostapd exited during hold: %v", de)
				default:
				}
			}
			if ftPeer {
				return errors.New("shared FT supervisor missed its stop deadline")
			}
			if ftRole != "" {
				return os.WriteFile(stopFile, nil, 0600)
			}
		}
		return nil
	}
	return errors.New("isolated BSS did not reach ENABLED before timeout")
}
