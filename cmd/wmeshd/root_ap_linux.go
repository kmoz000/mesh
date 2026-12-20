//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/nl80211"
)

var rootAPToken = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)

func isQSDKWDSAPName(name string) bool {
	if !strings.HasPrefix(name, "ath") {
		return false
	}
	unit, err := strconv.Atoi(name[3:])
	return err == nil && unit >= 0 && unit <= 31 && name == "ath"+strconv.Itoa(unit)
}

type rootAPConfig struct {
	Interface, Bridge, SSID, Radio, Band string
	Channel, Center, WidthMHz            int
	WDS, MultiAPBackhaul                 bool
}

func validRootAPChannel(control, center int) bool {
	if control < 1 || control > 233 || control%4 != 1 || center < 15 || center > 207 || (center-15)%32 != 0 {
		return false
	}
	d := control - center
	return d == -14 || d == -10 || d == -6 || d == -2 || d == 2 || d == 6 || d == 10 || d == 14
}

func validRootAP5GHzChannel(control, center int) bool {
	return center == 155 && (control == 149 || control == 153 || control == 157 || control == 161)
}

func validRootAP320Channel(control, center int) bool {
	if control < 1 || control > 233 || control%4 != 1 || center < 31 || center > 191 || (center-31)%32 != 0 {
		return false
	}
	d := control - center
	if d < 0 {
		d = -d
	}
	return d >= 2 && d <= 30 && d%4 == 2
}

// renderRootAPConfig keeps the derived SAE password out of process arguments
// and logs. The caller writes this to a root-only file in volatile storage.
func renderRootAPConfig(c rootAPConfig, password string) (string, error) {
	if !rootAPToken.MatchString(c.Interface) || !(strings.HasPrefix(c.Interface, "wmbh") || c.WDS && isQSDKWDSAPName(c.Interface)) || len(c.Interface) >= 16 ||
		!rootAPToken.MatchString(c.Bridge) || len(c.Bridge) >= 16 ||
		!rootAPToken.MatchString(c.SSID) || !rootAPToken.MatchString(c.Radio) || len(c.Radio) >= 16 ||
		len(password) != 64 {
		return "", errors.New("invalid root AP interface, bridge, SSID, radio, channel, center or key")
	}
	var radioProfile string
	mode := "a"
	switch c.Band {
	case "6g":
		width := c.WidthMHz
		if width == 0 {
			width = 160 // Preserve the measured T2 default.
		}
		switch width {
		case 160:
			if !validRootAPChannel(c.Channel, c.Center) {
				return "", errors.New("invalid 160 MHz 6 GHz root AP channel or center")
			}
			radioProfile = fmt.Sprintf("op_class=134\nieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\neht_oper_chwidth=2\neht_oper_centr_freq_seg0_idx=%d\n", c.Center)
		case 320:
			if !validRootAP320Channel(c.Channel, c.Center) {
				return "", errors.New("invalid 320 MHz 6 GHz root AP channel or center")
			}
			// In 6 GHz hostapd derives width from op_class, not
			// eht_oper_chwidth. A fixed primary 129 uses center 159.
			radioProfile = fmt.Sprintf("op_class=137\nieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\neht_oper_centr_freq_seg0_idx=%d\n", c.Center)
		default:
			return "", errors.New("6 GHz root AP width must be 160 or 320 MHz")
		}
	case "2g":
		if !c.WDS || !isQSDKWDSAPName(c.Interface) || (c.WidthMHz != 0 && c.WidthMHz != 20) ||
			c.Channel < 1 || c.Channel > 13 || c.Channel != c.Center {
			return "", errors.New("2.4 GHz root AP requires a numeric QSDK WDS interface and HT20 channel 1–13 with matching center")
		}
		mode = "g"
		radioProfile = "ieee80211n=1\n"
	case "5g":
		if c.WidthMHz != 0 && c.WidthMHz != 80 {
			return "", errors.New("5 GHz root AP width must be 80 MHz")
		}
		if !validRootAP5GHzChannel(c.Channel, c.Center) {
			return "", errors.New("invalid 5 GHz root AP channel or center")
		}
		// QSDK's wifi1 EHT80 profile requires a secondary 20 MHz channel
		// offset. Pair 149/153 and 157/161, as in its hostapd config.
		secondaryOffset := "[HT40+]"
		if c.Channel == 153 || c.Channel == 161 {
			secondaryOffset = "[HT40-]"
		}
		radioProfile = fmt.Sprintf("ieee80211n=1\nieee80211ac=1\nieee80211ax=1\nieee80211be=1\nht_capab=%s\neht_oper_chwidth=1\neht_oper_centr_freq_seg0_idx=%d\n", secondaryOffset, c.Center)
	default:
		return "", errors.New("root AP band must be 2g, 5g or 6g")
	}
	wds := ""
	if c.WDS {
		wds = "wds_sta=1\nwds_bridge=" + c.Bridge + "\n"
	}
	multiAP := ""
	if c.MultiAPBackhaul {
		if !c.WDS {
			return "", errors.New("Multi-AP backhaul requires WDS")
		}
		multiAP = "multi_ap=1\n"
	}
	sae := "sae_pwe=2"
	cipher := "wpa_pairwise=CCMP"
	if c.Band == "2g" || isQSDKWDSAPName(c.Interface) && c.MultiAPBackhaul {
		sae, cipher = "sae_pwe=1", "rsn_pairwise=CCMP"
		if c.Band == "5g" {
			// The qualified T2 hostapd advertised the 80 MHz layout to
			// VHT, HE and EHT stations using the same configured center.
			radioProfile += fmt.Sprintf("op_class=128\nvht_oper_chwidth=1\nvht_oper_centr_freq_seg0_idx=%d\nhe_oper_chwidth=1\nhe_oper_centr_freq_seg0_idx=%d\n", c.Center, c.Center)
		}
	}
	return fmt.Sprintf("interface=%s\ndriver=nl80211\nctrl_interface=/var/run/hostapd-%s\nbridge=%s\n%s%sssid=%s\nhw_mode=%s\nchannel=%d\n%swmm_enabled=1\nwpa=2\nwpa_key_mgmt=SAE\nsae_password=%s\n%s\nieee80211w=2\n%s\n",
		c.Interface, c.Radio, c.Bridge, wds, multiAP, c.SSID, mode, c.Channel, radioProfile, password, sae, cipher), nil
}

func writePrivateAtomic(path string, data []byte) error {
	return writeAPFile(path, data, "")
}

// Only numeric AP hostapd configs carry this comment. It binds a render to
// its lease, original inode and exact contents without a second secret file.
func apConfigStamp(st os.FileInfo, index string, data []byte) string {
	inode := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("# cameshd-generated %s %d %d %x", index, inode.Dev, inode.Ino, sha256.Sum256(data))
}

func writeAPFile(path string, data []byte, index string) error {
	if !filepath.IsAbs(path) {
		return errors.New("output path must be absolute")
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".wmeshd-root-ap-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if index != "" {
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(f, apConfigStamp(st, index, data)); err != nil {
			return err
		}
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func runRootAP(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: root-ap <render|mlo-private-check|mlo-preflight|mlo-lease|mlo-trial|mlo-recover> ...")
	}
	switch args[0] {
	case "hold-auto-ath":
		return rootAPHoldNumeric(args[1:])
	case "render":
		return rootAPRender(args[1:])
	case "mlo-trial", "mlo-lease", "mlo-private-check":
		return rootAPMLO(args[1:], args[0])
	case "mlo-preflight":
		return rootAPMLOPreflight(args[1:])
	case "mlo-recover", "mlo-recover-watch":
		return rootAPRecover(args[1:], args[0])
	default:
		return errors.New("usage: root-ap <render|mlo-private-check|mlo-preflight|mlo-lease|mlo-trial|mlo-recover> ...")
	}
}

func readRootAPSAEFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || !ok || owner.Uid != 0 {
		return nil, errors.New("SAE file must be root-owned, regular, and mode 0600")
	}
	return readPrivateFile(path, 128)
}

func rootAPRender(args []string) error {
	fs := flag.NewFlagSet("root-ap render", flag.ContinueOnError)
	saeFile := fs.String("sae-file", "", "owner-only file with the derived 64-hex SAE password")
	output := fs.String("output", "", "private hostapd config output path")
	iface := fs.String("if", "wmbh0", "dedicated AP interface")
	radio := fs.String("radio", "wifi2", "QSDK radio interface")
	band := fs.String("band", "6g", "2g, 5g or 6g radio profile")
	bridge := fs.String("bridge", "br-lan", "root bridge")
	ssid := fs.String("ssid", "wmesh-bh", "backhaul SSID")
	channel := fs.Int("channel", 129, "control channel")
	center := fs.Int("center", 143, "operating center channel (143 for 160 MHz; 159 for 320 MHz on channel 129)")
	width := fs.Int("width", 0, "2.4 GHz: 20 MHz; 5 GHz: 80 MHz; 6 GHz: 160 or 320 MHz")
	beacon := fs.Int("beacon", 0, "same-PHY stock AP beacon interval for a numeric QSDK WDS VAP")
	wds := fs.Bool("wds", false, "allow four-address station forwarding into the configured bridge")
	multiAP := fs.Bool("multi-ap-backhaul", false, "advertise a Multi-AP backhaul BSS; requires -wds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cleanOutput := filepath.Clean(*output)
	numericRuntime := isQSDKWDSAPName(*iface) && *wds && cleanOutput == "/var/run/wmeshd-root-ap-"+*iface+"/hostapd.conf"
	if fs.NArg() != 0 || *saeFile == "" || *output == "" || !(strings.HasPrefix(cleanOutput, "/tmp/") || numericRuntime) {
		return errors.New("root-ap render needs -sae-file and a /tmp output path")
	}
	secret, err := readRootAPSAEFile(*saeFile)
	if err != nil {
		return err
	}
	defer clear(secret)
	password := strings.TrimSpace(string(secret))
	if len(password) != 64 {
		return errors.New("SAE file must contain exactly 64 hex characters")
	}
	if _, err := hex.DecodeString(password); err != nil {
		return errors.New("SAE file must contain exactly 64 hex characters")
	}
	config, err := renderRootAPConfig(rootAPConfig{*iface, *bridge, *ssid, *radio, *band, *channel, *center, *width, *wds, *multiAP}, password)
	if err != nil {
		return err
	}
	if *beacon != 0 {
		if !isQSDKWDSAPName(*iface) || *beacon < 15 || *beacon > 65535 {
			return errors.New("invalid QSDK AP beacon interval")
		}
		config += fmt.Sprintf("beacon_int=%d\n", *beacon)
	}
	if numericRuntime {
		raw, e := readPrivateFile(filepath.Join(filepath.Dir(cleanOutput), "ifindex"), 32)
		if e != nil {
			return e
		}
		index := strings.TrimSpace(string(raw))
		n, e := strconv.Atoi(index)
		if e != nil || n <= 0 || strconv.Itoa(n) != index {
			return errors.New("numeric AP ifindex missing")
		}
		return writeAPFile(cleanOutput, []byte(config), index)
	}
	return writePrivateAtomic(*output, []byte(config))
}

// The privileged supervisor passes a private rendezvous directory. The helper
// keeps both the lease lock and the nl80211 owner socket until the supervisor
// stops. Never adopt an extant device, even if a stale marker names it.
func privateAPDir(path string, create bool) (*os.File, error) {
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		f.Close()
		return nil, errors.New("unsafe root AP lease directory")
	}
	return f, nil
}

func rootAPReceiptMatches(root string, iface nl80211.Interface, mac [6]byte) bool {
	base := filepath.Join(root, iface.Name)
	raw, err := os.ReadFile(filepath.Join(base, "ifindex"))
	if err != nil || strings.TrimSpace(string(raw)) != strconv.Itoa(iface.Ifindex) {
		return false
	}
	link, err := os.Readlink(filepath.Join(base, "phy80211"))
	if err != nil || filepath.Base(link) != "phy"+strconv.Itoa(iface.Wiphy) {
		return false
	}
	address, err := os.ReadFile(filepath.Join(base, "address"))
	return err == nil && strings.TrimSpace(string(address)) == net.HardwareAddr(mac[:]).String()
}

// Called before releasing the existing directory lock. Anchor file operations
// to the held directory, even if its public pathname gets renamed meanwhile.
func cleanupNumericAPFiles(dir string, held *os.File, iface nl80211.Interface, mac [6]byte) {
	heldInfo, err := held.Stat()
	current, liveErr := os.Lstat(dir)
	if err != nil || liveErr != nil || !os.SameFile(heldInfo, current) {
		return
	}
	// Reaffirm the existing exclusive lock. A different open description
	// holding it means another owner is active, even if stamps look familiar.
	if syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	base := "/proc/self/fd/" + strconv.FormatUint(uint64(held.Fd()), 10)
	private := func(name string) (os.FileInfo, bool) {
		st, e := os.Lstat(filepath.Join(base, name))
		return st, e == nil && st.Mode().IsRegular() && st.Mode().Perm() == 0600 && st.Sys().(*syscall.Stat_t).Uid == heldInfo.Sys().(*syscall.Stat_t).Uid
	}
	matches := func(name, expected string) bool {
		if _, ok := private(name); !ok {
			return false
		}
		raw, e := readPrivateFile(filepath.Join(base, name), 128)
		return e == nil && string(raw) == expected+"\n"
	}
	index := strconv.Itoa(iface.Ifindex)
	if !matches("owner", fmt.Sprintf("phy%d:%s", iface.Wiphy, iface.Name)) || !matches("ifindex", index) || !matches("mac", net.HardwareAddr(mac[:]).String()) {
		return
	}
	configPath := filepath.Join(base, "hostapd.conf")
	if st, ok := private("hostapd.conf"); ok {
		raw, e := readPrivateFile(configPath, 65536)
		if e == nil {
			stamp, body, found := bytes.Cut(raw, []byte{'\n'})
			if found && string(stamp) == apConfigStamp(st, index, body) {
				_ = os.Remove(configPath)
			}
			clear(raw)
		}
	}
	if matches("qsdk-ready", index) {
		_ = os.Remove(filepath.Join(base, "qsdk-ready"))
	}
	for _, name := range []string{"owner", "ifindex", "mac"} {
		_ = os.Remove(filepath.Join(base, name))
	}
	// Remove only an empty directory and only while it still names this lock.
	if current, e := os.Lstat(dir); e == nil && os.SameFile(heldInfo, current) {
		_ = syscall.Rmdir(dir)
	}
}

func uniqueRootAPMAC(ifindex int, mac [6]byte, devices []net.Interface) bool {
	for _, dev := range devices {
		if dev.Index != ifindex && bytes.Equal(dev.HardwareAddr, mac[:]) {
			return false
		}
	}
	return true
}

func numericAPCandidates(preferred string) []string {
	names := make([]string, 0, 28)
	// ath0..ath3 are stock T2 BSSes and can be temporarily absent at boot.
	for n := 4; n <= 31; n++ {
		name := "ath" + strconv.Itoa(n)
		if name == preferred {
			names = append([]string{name}, names...)
		} else {
			names = append(names, name)
		}
	}
	return names
}

func rootAPHoldNumeric(args []string) error {
	fs := flag.NewFlagSet("hold-auto-ath", flag.ContinueOnError)
	radio := fs.String("radio", "", "QSDK radio netdev")
	ready := fs.String("ready-dir", "", "private supervisor rendezvous under /tmp/run")
	parent := fs.Int("parent", 0, "supervisor PID")
	pairSpec := fs.String("pair-station", "", "hold two APs beside this live WDS station: name,ifindex,station MAC,BSSID")
	pairTTL := fs.Duration("pair-duration", 0, "explicit pair lease lifetime (max 60s)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *parent <= 1 || os.Getppid() != *parent || !rootAPToken.MatchString(*radio) ||
		len(*radio) >= 16 || filepath.Dir(*ready) != "/tmp/run" || !strings.HasPrefix(filepath.Base(*ready), "wmeshd-ap-ready.") {
		return errors.New("invalid parent, radio or rendezvous")
	}
	rd, err := privateAPDir(*ready, false)
	if err != nil {
		return err
	}
	defer rd.Close()
	raw, err := os.Readlink(filepath.Join("/sys/class/net", *radio, "phy80211"))
	if err != nil {
		return err
	}
	label := filepath.Base(raw)
	phy, err := strconv.Atoi(strings.TrimPrefix(label, "phy"))
	if err != nil || phy < 0 || label != "phy"+strconv.Itoa(phy) {
		return errors.New("invalid AP phy")
	}
	pair, err := parseAPHoldPair(*pairSpec, *pairTTL, phy)
	if err != nil {
		return err
	}
	leaseDir := "/var/run/wmeshd-auto-ath-" + label
	lock, err := privateAPDir(leaseDir, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("AP allocator already running on radio")
	}
	prior, _ := os.ReadFile(filepath.Join(leaseDir, "selected"))
	socket, err := nl80211.Open()
	if err != nil {
		return err
	}
	defer socket.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer stop()
	if pair != nil {
		// The fixture's parent is the directly spawning single-threaded ash.
		// Keep this kernel task alive so even a stopped worker loses its
		// socket-owned APs when its supervisor disappears.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if _, _, e := syscall.Syscall6(syscall.SYS_PRCTL, 1, uintptr(syscall.SIGKILL), 0, 0, 0, 0); e != 0 {
			return e
		}
		if os.Getppid() != *parent {
			return errors.New("pair supervisor changed")
		}
		if _, e := os.Lstat(filepath.Join(*ready, "interfaces")); !errors.Is(e, os.ErrNotExist) {
			return errors.New("pair rendezvous already exists or cannot be inspected")
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *pairTTL)
		defer cancel()
		if err := pair.check(ctx); err != nil {
			return err
		}
	}
	var names []string
	var identities []func() bool
	for _, name := range numericAPCandidates(strings.TrimSpace(string(prior))) {
		if _, e := os.Lstat(filepath.Join("/sys/class/net", name)); !errors.Is(e, os.ErrNotExist) {
			continue
		}
		// Reserve configured QSDK radio-unit aliases even if their stock BSS
		// is currently down. Kernel NEW_INTERFACE arbitrates concurrent creators.
		if _, e := os.Lstat(filepath.Join("/sys/class/net", "wifi"+name[3:])); !errors.Is(e, os.ErrNotExist) {
			continue
		}
		dir := "/var/run/wmeshd-root-ap-" + name
		held, e := privateAPDir(dir, true)
		if e != nil {
			return e
		}
		if e = syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
			held.Close()
			continue
		}
		if pair != nil {
			if err := pair.check(ctx); err != nil || os.Getppid() != *parent {
				held.Close()
				return errors.Join(errors.New("pair admission lost its station or supervisor"), err)
			}
		}
		iface, mac, e := socket.NewOwnedInterface(phy, name, nl80211.InterfaceTypeAP)
		if e != nil {
			held.Close()
			if errors.Is(e, syscall.EEXIST) {
				continue
			}
			return fmt.Errorf("create numeric AP on %s: %w", label, e)
		}
		defer held.Close()
		if iface.Name != name || iface.Wiphy != phy || iface.Ifindex <= 0 || mac == ([6]byte{}) || mac[0]&1 != 0 {
			return errors.New("invalid nl80211 AP creation receipt")
		}
		matches := func() bool { return rootAPReceiptMatches("/sys/class/net", iface, mac) }
		defer func() {
			if matches() {
				_ = socket.DeleteInterface(iface.Ifindex)
			}
		}()
		if !matches() {
			return errors.New("live AP differs from kernel creation receipt")
		}
		devices, err := net.Interfaces()
		if err != nil || !uniqueRootAPMAC(iface.Ifindex, mac, devices) {
			return errors.New("firmware-assigned AP MAC could not be confirmed unique")
		}
		// Previous owners cannot authorize this newly created ifindex. Publish
		// the identity last, after every companion file is private and ready.
		for _, stale := range []string{"owner", "qsdk-ready"} {
			if e := os.Remove(filepath.Join(dir, stale)); e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
		}
		for _, item := range []struct{ file, value string }{
			{"ifindex", strconv.Itoa(iface.Ifindex)}, {"mac", net.HardwareAddr(mac[:]).String()}, {"owner", label + ":" + name},
		} {
			if e := writePrivateAtomic(filepath.Join(dir, item.file), []byte(item.value+"\n")); e != nil {
				return e
			}
		}
		defer func() {
			if matches() {
				cleanupNumericAPFiles(dir, held, iface, mac)
			}
		}()
		names = append(names, name)
		identities = append(identities, matches)
		if pair != nil && len(names) == 1 {
			continue
		}
		for _, match := range identities {
			if !match() {
				return errors.New("numeric VIF changed before activation")
			}
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if pair == nil {
			if e := writePrivateAtomic(filepath.Join(leaseDir, "selected"), []byte(name+"\n")); e != nil {
				return e
			}
			if e := writePrivateAtomic(filepath.Join(*ready, "interface"), []byte(name+"\n")); e != nil {
				return e
			}
		} else {
			if e := pair.check(ctx); e != nil {
				return e
			}
			withdraw, e := publishAPPair(*ready, names)
			if e != nil {
				return e
			}
			defer withdraw()
		}
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
				if os.Getppid() != *parent {
					return nil
				}
				for _, match := range identities {
					if !match() {
						return errors.New("numeric AP replaced or removed")
					}
				}
				if pair != nil {
					if e := pair.check(ctx); e != nil {
						return e
					}
				}
			}
		}
	}
	return errors.New("no free QSDK WDS AP unit in ath4..ath31")
}
