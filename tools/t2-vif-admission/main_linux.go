// A target-local one-shot for a spare T2 radio. The parent listens for the kernel
// creation notification before launching a separate socket-owning process.
package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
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

type identity struct {
	Name         string
	Ifindex, PHY int
	MAC          string
}

func fromReply(it nl80211.Interface, mac [6]byte) identity {
	return identity{it.Name, it.Ifindex, it.Wiphy, net.HardwareAddr(mac[:]).String()}
}
func phy(name string) (int, error) {
	path, err := filepath.EvalSymlinks("/sys/class/net/" + name + "/phy80211")
	if err != nil {
		return -1, err
	}
	return strconv.Atoi(strings.TrimPrefix(filepath.Base(path), "phy"))
}
func current(name string) (identity, error) {
	if _, err := os.Stat("/sys/class/net/" + name); err != nil {
		return identity{}, err
	}
	it, err := net.InterfaceByName(name)
	if err != nil {
		return identity{}, err
	}
	p, err := phy(name)
	if err != nil {
		return identity{}, err
	}
	return identity{name, it.Index, p, it.HardwareAddr.String()}, nil
}
func child(name string, n int) error {
	s, err := nl80211.Open()
	if err != nil {
		return err
	}
	defer s.Close()
	it, mac, err := s.NewOwnedInterface(n, name, mode(name))
	if err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(fromReply(it, mac)); err != nil {
		return err
	}
	time.Sleep(2 * time.Second)
	return nil
}

func monitor(listener *nl80211.EventListener, name string, phy int) (identity, error) {
	buf := make([]byte, 32768)
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
		ev, err := listener.Recv(buf)
		if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN) {
			continue
		}
		if err != nil {
			return identity{}, err
		}
		if it, ok := ev.CreatedInterface(mode(name)); ok && it.Name == name && it.Wiphy == phy {
			return fromReply(it, ev.MAC), nil
		}
	}
	return identity{}, errors.New("event timed out")
}
func restore(observed identity, read func(string) (identity, error), del func(int) error, alternateMAC string) error {
	live, err := read(observed.Name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	alternate := observed
	alternate.MAC = alternateMAC
	if (observed != live && (alternateMAC == "" || alternate != live)) || live.Ifindex <= 0 {
		return errors.New("receipt mismatch; VIF retained")
	}
	if err := del(live.Ifindex); err != nil {
		return err
	}
	if _, err := read(observed.Name); !errors.Is(err, os.ErrNotExist) {
		return errors.New("VIF still present after delete")
	}
	return nil
}

var nativeAPName = regexp.MustCompile("^ath[4-9]$")

func mode(name string) uint32 {
	if strings.HasPrefix(name, "cap") || nativeAPName.MatchString(name) {
		return nl80211.InterfaceTypeAP
	}
	return nl80211.InterfaceTypeStation
}

// changeMAC addresses the owned netdevice by ifindex. IFF_UP and all routes
// are left untouched.
func changeMAC(idx int, mac net.HardwareAddr) error {
	if idx <= 0 || len(mac) != 6 || mac[0]&3 != 2 {
		return errors.New("invalid private MAC or ifindex")
	}
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW, syscall.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	timeout := syscall.NsecToTimeval(int64(time.Second))
	if err = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
		return err
	}
	var req [44]byte
	e := binary.NativeEndian
	e.PutUint32(req[:], uint32(len(req)))
	e.PutUint16(req[4:], syscall.RTM_NEWLINK)
	e.PutUint16(req[6:], syscall.NLM_F_REQUEST|syscall.NLM_F_ACK)
	e.PutUint32(req[8:], 1)
	e.PutUint32(req[20:], uint32(idx))
	e.PutUint16(req[32:], 10)
	e.PutUint16(req[34:], syscall.IFLA_ADDRESS)
	copy(req[36:], mac)
	if err = syscall.Sendto(fd, req[:], 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return err
	}
	var buf [256]byte
	n, from, err := syscall.Recvfrom(fd, buf[:], 0)
	if err != nil {
		return err
	}
	kernel, ok := from.(*syscall.SockaddrNetlink)
	if !ok || kernel.Pid != 0 || n < 20 || e.Uint16(buf[4:]) != syscall.NLMSG_ERROR || e.Uint32(buf[8:]) != 1 {
		return errors.New("missing kernel link acknowledgment")
	}
	if errno := int32(e.Uint32(buf[16:])); errno != 0 {
		return syscall.Errno(-errno)
	}
	return nil
}
func run(ap bool, mac string) error {
	var desired net.HardwareAddr
	if mac != "" {
		var err error
		desired, err = net.ParseMAC(mac)
		if err != nil || len(desired) != 6 || desired[0]&3 != 2 || desired.String() != mac {
			return errors.New("expected six-octet private unicast MAC")
		}
		links, err := net.Interfaces()
		if err != nil {
			return err
		}
		for _, link := range links {
			if link.HardwareAddr.String() == mac {
				return errors.New("address already in use")
			}
		}
	}

	n, err := phy("ath3")
	if err != nil {
		return err
	}
	prefix, bh := "csta", "wmbhsta0"
	if ap {
		prefix, bh = "cap", "wmbh0"
	}
	b, err := phy(bh)
	if err != nil || n == b {
		return errors.New("expected separate backhaul PHY")
	}
	var token [4]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	var nonce strings.Builder
	for _, b := range token {
		nonce.WriteByte('a' + b>>4)
		nonce.WriteByte('a' + b&15)
	}
	name := prefix + nonce.String() + "1"
	listener, err := nl80211.OpenEventListener("config")
	if err != nil {
		return err
	}
	defer listener.Close()
	if _, err := current(name); !errors.Is(err, os.ErrNotExist) {
		return errors.New("trial name unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "child", name, strconv.Itoa(n))
	reply, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	event, eventErr := monitor(listener, name, n)
	var readback identity
	var observedDown bool
	if eventErr == nil {
		readback, err = current(name)
		if nic, lookupErr := net.InterfaceByName(name); lookupErr == nil {
			observedDown = nic.Flags&net.FlagUp == 0
			fmt.Printf("admin_down=%t\n", observedDown)
		}
		fmt.Printf("event=%+v readback=%+v read_error=%v\n", event, readback, err)
	}
	var unicast identity
	decoded := json.NewDecoder(reply).Decode(&unicast) == nil && unicast.Name == name && unicast.PHY == n && unicast.Ifindex > 0 && unicast.MAC != ""
	var macErr error
	if mac != "" {
		if !decoded || eventErr != nil || readback != event || unicast != event || !observedDown {
			macErr = errors.New("missing exact identity before changing MAC")
		} else {
			macErr = changeMAC(unicast.Ifindex, desired)
			if macErr == nil {
				updated, e := current(name)
				want := unicast
				want.MAC = mac
				nic, ne := net.InterfaceByIndex(unicast.Ifindex)
				if e != nil || updated != want || ne != nil || nic.Flags&net.FlagUp != 0 {
					macErr = errors.New("MAC or admin-down readback mismatch")
				} else {
					fmt.Printf("updated=%+v admin_down=true\n", updated)
				}
			}
		}
	}
	childErr := cmd.Wait()
	fmt.Printf("reply=%+v child_error=%v event_error=%v\n", unicast, childErr, eventErr)
	owner := event
	if eventErr != nil {
		if !decoded {
			return fmt.Errorf("neither event nor reply identifies created station: %v (child %v)", eventErr, childErr)
		}
		owner = unicast
	}
	if eventErr == nil && decoded && event != unicast {
		return errors.New("conflicting kernel identities")
	}
	time.Sleep(300 * time.Millisecond)
	_, probeErr := current(name)
	cleanupErr := restore(owner, current, nl80211.DeleteInterface, mac)
	if cleanupErr != nil {
		return cleanupErr
	}
	if !errors.Is(probeErr, os.ErrNotExist) {
		return errors.New("socket left VIF; independent watchdog removed owned VIF")
	}
	if eventErr != nil || !decoded || childErr != nil || readback != owner || !observedDown {
		return errors.New("incomplete creation evidence")
	}
	if macErr != nil {
		return fmt.Errorf("set station MAC: %w", macErr)
	}
	fmt.Println("confirmed=kernel_creation_reply,event,sysfs,socket_cleanup")
	return nil
}
func main() {
	deadline := 18 * time.Second
	if len(os.Args) > 1 && (os.Args[1] == "bss-trial-indoor" || os.Args[1] == "bss-trial-2g" || os.Args[1] == "ap-holder" || os.Args[1] == "bss-roam-2g" || os.Args[1] == "bss-ft-2g" || os.Args[1] == "bss-trial-5g") {
		deadline = 105 * time.Second
	}
	if len(os.Args) > 1 && (os.Args[1] == "station-trial" || os.Args[1] == "station-trial24" || os.Args[1] == "station-trial5") {
		deadline = 60 * time.Second
	}
	if len(os.Args) > 1 && (os.Args[1] == "bss-native4-5g" || os.Args[1] == "btm-ap-holder" || os.Args[1] == "bss-btm-2g" || os.Args[1] == "bss-ft-btm-2g" || os.Args[1] == "ap-holder" && len(os.Args) > 2 && nativeAPName.MatchString(os.Args[2])) {
		deadline = 260 * time.Second
	}
	timer := time.AfterFunc(deadline, func() { os.Exit(2) })
	defer timer.Stop()
	var err error
	switch {
	case len(os.Args) > 1 && (os.Args[1] == "station-trial" || os.Args[1] == "station-trial24" || os.Args[1] == "station-trial5"):
		err = stationTrialMain(os.Args[2:], os.Args[1])
	case len(os.Args) == 2 && os.Args[1] == "bss-endpoint-free":
		err = apEndpointFree()
	case len(os.Args) == 4 && os.Args[1] == "bss-native4-5g":
		err = runAPTrial("ath1", true, os.Args[2], os.Args[3], "", false)
	case len(os.Args) == 4 && os.Args[1] == "bss-btm-2g":
		err = runAPTrial("ath0", true, os.Args[2], os.Args[3], "", true)
	case len(os.Args) == 4 && os.Args[1] == "bss-roam-2g":
		err = runAPTrial("ath0", true, os.Args[2], os.Args[3], "", false)
	case len(os.Args) == 5 && os.Args[1] == "bss-ft-btm-2g":
		err = runAPTrial("ath0", true, os.Args[2], os.Args[3], os.Args[4], true)
	case len(os.Args) == 5 && os.Args[1] == "bss-ft-2g":
		err = runAPTrial("ath0", true, os.Args[2], os.Args[3], os.Args[4], false)
	case len(os.Args) == 2 && os.Args[1] == "bss-preflight":
		err = runAPTrial("ath3", false, "", "", "", false)
	case len(os.Args) == 2 && os.Args[1] == "bss-preflight-5g":
		err = runAPTrial("ath1", false, "", "", "", false)
	case len(os.Args) == 2 && os.Args[1] == "bss-preflight-2g":
		err = runAPTrial("ath0", false, "", "", "", false)
	case (len(os.Args) == 2 || len(os.Args) == 3) && (os.Args[1] == "bss-trial-indoor" || os.Args[1] == "bss-trial-2g" || os.Args[1] == "bss-trial-5g"):
		file := ""
		if len(os.Args) == 3 {
			file = os.Args[2]
		}
		stock := "ath3"
		if os.Args[1] == "bss-trial-2g" {
			stock = "ath0"
		} else if os.Args[1] == "bss-trial-5g" {
			stock = "ath1"
		}
		err = runAPTrial(stock, true, file, "", "", false)
	case len(os.Args) == 4 && (os.Args[1] == "ap-holder" && (nativeAPName.MatchString(os.Args[2]) || regexp.MustCompile("^(cap[a-p]{8}|csta[a-p]{8})1$").MatchString(os.Args[2])) || os.Args[1] == "btm-ap-holder" && regexp.MustCompile("^cap[a-p]{8}1$").MatchString(os.Args[2])):
		var n int
		n, err = strconv.Atoi(os.Args[3])
		if err == nil {
			err = heldAP(os.Args[2], n)
		}
	case len(os.Args) == 2 && (os.Args[1] == "admit" || os.Args[1] == "admit-ap"):
		err = run(os.Args[1] == "admit-ap", "")
	case len(os.Args) == 3 && os.Args[1] == "admit-mac":
		err = run(false, os.Args[2])
	case len(os.Args) == 4 && os.Args[1] == "child" && regexp.MustCompile("^(cap|csta)[a-p]{8}1$").MatchString(os.Args[2]):
		n, e := strconv.Atoi(os.Args[3])
		if e != nil {
			err = e
		} else {
			err = child(os.Args[2], n)
		}
	default:
		err = errors.New("usage: t2-vif-admission admit|admit-ap|admit-mac MAC|bss-preflight|bss-trial-indoor [private-sae-file]|station-trial BSSID MAC private-sae-file")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
