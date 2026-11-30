// This disposable fixture only allocates and holds two initially DOWN station
// VIFs. Their kernel lifetime is tied to its netlink socket, including SIGKILL.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/nl80211"
)

type receipt struct {
	iface nl80211.Interface
	mac   net.HardwareAddr
}

func fourAddrState(it nl80211.Interface) string {
	switch {
	case !it.HaveFourAddr:
		return "omitted"
	case it.InvalidFourAddr:
		return "malformed"
	case it.FourAddr:
		return "on"
	default:
		return "off"
	}
}

func identity(it nl80211.Interface) string {
	mac := "unreported"
	if it.HaveMAC {
		mac = net.HardwareAddr(it.MAC[:]).String()
	}
	return fmt.Sprintf("name=%s ifindex=%d phy=%d type=%d mac=%s fouraddr=%s", it.Name, it.Ifindex, it.Wiphy, it.Type, mac, fourAddrState(it))
}

func confirm(socket *nl80211.Client, r receipt, requireDown bool) error {
	all, err := socket.Interfaces()
	if err != nil {
		return err
	}
	for _, it := range all {
		if it.Ifindex != r.iface.Ifindex {
			continue
		}
		dev, err := net.InterfaceByIndex(it.Ifindex)
		if err != nil {
			return err
		}
		if it.Name != r.iface.Name || it.Wiphy != r.iface.Wiphy || it.Type != nl80211.InterfaceTypeStation ||
			dev.Name != it.Name || (it.HaveMAC && net.HardwareAddr(it.MAC[:]).String() != r.mac.String()) ||
			!it.FourAddr || dev.HardwareAddr.String() != r.mac.String() || (requireDown && dev.Flags&net.FlagUp != 0) {
			base := filepath.Join("/sys/class/net", dev.Name)
			flags, e := os.ReadFile(filepath.Join(base, "flags"))
			rawFlags := "unavailable"
			if e == nil {
				rawFlags = strings.TrimSpace(string(flags))
			}
			phy, e := os.Readlink(filepath.Join(base, "phy80211"))
			kernelPHY := "unavailable"
			if e == nil {
				kernelPHY = filepath.Base(phy)
			}
			return fmt.Errorf("station readback mismatch: requested fouraddr=on require_down=%t; creation {%s} receipt_mac=%s; nl80211 {%s}; netdev {name=%s ifindex=%d phy=%s mac=%s flags=%s admin_up=%t}", requireDown, identity(r.iface), r.mac, identity(it), dev.Name, dev.Index, kernelPHY, dev.HardwareAddr, rawFlags, dev.Flags&net.FlagUp != 0)
		}
		return nil
	}
	return fmt.Errorf("station absent from nl80211 dump: creation {%s} receipt_mac=%s", identity(r.iface), r.mac)
}

func hold() error {
	if len(os.Args) != 4 {
		return errors.New("use hold PARENT_PID PHY pair")
	}
	parent, err := strconv.Atoi(os.Args[1])
	if err != nil || parent <= 1 || os.Args[3] != "pair" {
		return errors.New("invalid invocation")
	}
	if _, _, e := syscall.Syscall6(syscall.SYS_PRCTL, 1, uintptr(syscall.SIGKILL), 0, 0, 0, 0); e != 0 {
		return e
	}
	if os.Getppid() != parent {
		return errors.New("supervisor gone")
	}
	phy, err := strconv.Atoi(strings.TrimPrefix(os.Args[2], "phy"))
	if err != nil || phy < 0 || os.Args[2] != fmt.Sprintf("phy%d", phy) {
		return errors.New("invalid PHY")
	}
	c, err := nl80211.Open()
	if err != nil {
		return err
	}
	defer c.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer stop()
	known := map[string]bool{}
	devices, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, d := range devices {
		known[d.HardwareAddr.String()] = true
	}
	var owned []receipt
	// QSDK extracts the trailing numeric unit from the VAP name.
	for _, name := range []string{"cawds24", "cawds25"} {
		it, mac, err := c.NewOwnedFourAddrStation(phy, name)
		if err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
		r := receipt{it, net.HardwareAddr(mac[:])}
		defer func() {
			if confirm(c, r, false) == nil {
				if err := c.DeleteInterface(r.iface.Ifindex); err != nil {
					fmt.Fprintln(os.Stderr, "delete owned VIF:", err)
				}
			}
		}()
		if err := confirm(c, r, true); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if mac == [6]byte{} || mac[0]&1 != 0 || known[r.mac.String()] {
			return fmt.Errorf("%s: firmware-assigned address is not unique (%s)", name, r.mac)
		}
		known[r.mac.String()] = true
		owned = append(owned, r)
		fmt.Printf("created=%s ifindex=%d phy=%d mac=%s fouraddr=on admin=down\n", name, it.Ifindex, phy, r.mac)
	}
	fmt.Println("held_pair=ready")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	deadline := time.After(110 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline:
			return errors.New("local deadline")
		case <-tick.C:
			for _, r := range owned {
				if err := confirm(c, r, true); err != nil {
					return err
				}
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(os.Args[0]), "stop")); err == nil {
				return nil
			}
		}
	}
}

func main() {
	if err := hold(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
