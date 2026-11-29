// A target-local one-shot for a spare T2 radio. The parent listens for the kernel
// creation notification before launching a separate socket-owning process.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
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
func restore(observed identity, read func(string) (identity, error), del func(int) error) error {
	live, err := read(observed.Name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if observed != live || live.Ifindex <= 0 {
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
func mode(name string) uint32 {
	if strings.HasPrefix(name, "cap") {
		return nl80211.InterfaceTypeAP
	}
	return nl80211.InterfaceTypeStation
}
func run(ap bool) error {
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
	var reply bytes.Buffer
	cmd.Stdout = &reply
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
	childErr := cmd.Wait()
	var unicast identity
	decoded := json.Unmarshal(reply.Bytes(), &unicast) == nil && unicast.Name == name && unicast.PHY == n && unicast.Ifindex > 0 && unicast.MAC != ""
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
	cleanupErr := restore(owner, current, nl80211.DeleteInterface)
	if cleanupErr != nil {
		return cleanupErr
	}
	if !errors.Is(probeErr, os.ErrNotExist) {
		return errors.New("socket left VIF; independent watchdog removed owned VIF")
	}
	if eventErr != nil || !decoded || childErr != nil || readback != owner || !observedDown {
		return errors.New("incomplete creation evidence")
	}
	fmt.Println("confirmed=kernel_creation_reply,event,sysfs,socket_cleanup")
	return nil
}
func main() {
	timer := time.AfterFunc(18*time.Second, func() { os.Exit(2) })
	defer timer.Stop()
	var err error
	switch {
	case len(os.Args) == 2 && (os.Args[1] == "admit" || os.Args[1] == "admit-ap"):
		err = run(os.Args[1] == "admit-ap")
	case len(os.Args) == 4 && os.Args[1] == "child" && regexp.MustCompile("^(cap|csta)[a-p]{8}1$").MatchString(os.Args[2]):
		n, e := strconv.Atoi(os.Args[3])
		if e != nil {
			err = e
		} else {
			err = child(os.Args[2], n)
		}
	default:
		err = errors.New("usage: t2-vif-admission admit|admit-ap")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
