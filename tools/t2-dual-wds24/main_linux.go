// This disposable fixture only allocates and holds two initially DOWN station
// VIFs. Their kernel lifetime is tied to its netlink socket, including SIGKILL.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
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

func readback(socket *nl80211.Client, r receipt, requireDown bool) (nl80211.Interface, error) {
	all, err := socket.Interfaces()
	if err != nil {
		return nl80211.Interface{}, err
	}
	for _, it := range all {
		if it.Ifindex != r.iface.Ifindex {
			continue
		}
		dev, err := net.InterfaceByIndex(it.Ifindex)
		if err != nil {
			return nl80211.Interface{}, err
		}
		if it.Name != r.iface.Name || it.Wiphy != r.iface.Wiphy || it.Type != nl80211.InterfaceTypeStation ||
			dev.Name != it.Name || !it.HaveMAC || net.HardwareAddr(it.MAC[:]).String() != r.mac.String() ||
			dev.HardwareAddr.String() != r.mac.String() || (requireDown && dev.Flags&net.FlagUp != 0) {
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
			return nl80211.Interface{}, fmt.Errorf("station readback mismatch: requested fouraddr=on require_down=%t; creation {%s} receipt_mac=%s; nl80211 {%s}; netdev {name=%s ifindex=%d phy=%s mac=%s flags=%s admin_up=%t}", requireDown, identity(r.iface), r.mac, identity(it), dev.Name, dev.Index, kernelPHY, dev.HardwareAddr, rawFlags, dev.Flags&net.FlagUp != 0)
		}
		return it, nil
	}
	return nl80211.Interface{}, fmt.Errorf("station absent from nl80211 dump: creation {%s} receipt_mac=%s", identity(r.iface), r.mac)
}

func verifyIdle(r receipt) error {
	name := r.iface.Name
	for _, path := range []string{"/sys/class/net/" + name + "/master", "/var/run/wpa_supplicant/" + name} {
		if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
			return fmt.Errorf("station already in use or inspection failed: %s", path)
		}
	}
	dev, err := net.InterfaceByIndex(r.iface.Ifindex)
	if err != nil {
		return err
	}
	addrs, err := dev.Addrs()
	if err != nil || len(addrs) != 0 {
		return fmt.Errorf("%s: could not confirm zero addresses", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "iw", "dev", name, "link").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "Not connected." {
		return fmt.Errorf("%s: unassociated readback %q: %v", name, strings.TrimSpace(string(out)), err)
	}
	return nil
}

func vendorReadback(c *nl80211.Client, r receipt) {
	for _, field := range []struct{ tool, get string }{{"cfg80211tool", "get_wds"}, {"cfg80211tool_mesh", "get_map"}, {"cfg80211tool_mesh", "get_MapBSSType"}} {
		if _, err := readback(c, r, true); err != nil {
			return
		}
		path, err := exec.LookPath(field.tool)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		raw, e := exec.CommandContext(ctx, "/bin/sh", path, r.iface.Name, field.get).CombinedOutput()
		cancel()
		fmt.Printf("vendor_readonly iface=%s getter=%s response=%q err=%v\n", r.iface.Name, field.get, strings.TrimSpace(string(raw)), e)
	}
}

func prepare(c *nl80211.Client, r receipt) error {
	if err := verifyIdle(r); err != nil {
		return err
	}
	before, err := readback(c, r, true)
	if err != nil {
		return err
	}
	fmt.Printf("pre_set {%s} admin=down unassociated=true\n", identity(before))
	switch fourAddrState(before) {
	case "off":
		if err := c.EnableStationFourAddr(before.Ifindex); err != nil {
			vendorReadback(c, r)
			return fmt.Errorf("SET_INTERFACE ifindex=%d fouraddr=1: %w", before.Ifindex, err)
		}
		fmt.Printf("SET_INTERFACE ifindex=%d fouraddr=1 ack=success\n", before.Ifindex)
	case "on":
	default:
		return fmt.Errorf("refusing unverified four-address state: %s", identity(before))
	}
	if err := verifyIdle(r); err != nil {
		return err
	}
	after, err := readback(c, r, true)
	if err != nil {
		return err
	}
	fmt.Printf("post_verify {%s} admin=down unassociated=true\n", identity(after))
	if !after.FourAddr {
		vendorReadback(c, r)
		return fmt.Errorf("GET_INTERFACE after setup has fouraddr=%s", fourAddrState(after))
	}
	return nil
}

func hold() error {
	if len(os.Args) != 4 && len(os.Args) != 5 {
		return errors.New("use hold PARENT_PID PHY pair | split SECOND_PHY")
	}
	parent, err := strconv.Atoi(os.Args[1])
	if err != nil || parent <= 1 || !((len(os.Args) == 4 && os.Args[3] == "pair") || (len(os.Args) == 5 && (os.Args[3] == "split" || os.Args[3] == "associate"))) {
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
	secondPHY := phy
	if len(os.Args) == 5 {
		secondPHY, err = strconv.Atoi(strings.TrimPrefix(os.Args[4], "phy"))
		if err != nil || secondPHY < 0 || phy == secondPHY || os.Args[4] != fmt.Sprintf("phy%d", secondPHY) {
			return errors.New("second PHY must be distinct")
		}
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
	for i, name := range []string{"cawds24", "cawds25"} {
		stationPHY := [2]int{phy, secondPHY}[i]
		it, mac, err := c.NewOwnedFourAddrStation(stationPHY, name)
		if err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
		r := receipt{it, net.HardwareAddr(mac[:])}
		defer func() {
			if _, e := readback(c, r, false); e == nil {
				if err := c.DeleteInterface(r.iface.Ifindex); err != nil {
					fmt.Fprintln(os.Stderr, "delete owned VIF:", err)
				}
			}
		}()
		if mac == [6]byte{} || mac[0]&1 != 0 || known[r.mac.String()] {
			return fmt.Errorf("%s: firmware-assigned address is not unique (%s)", name, r.mac)
		}
		if err := prepare(c, r); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		known[r.mac.String()] = true
		owned = append(owned, r)
		fmt.Printf("created=%s ifindex=%d phy=%d mac=%s fouraddr=on admin=down\n", name, it.Ifindex, stationPHY, r.mac)
	}
	for _, r := range owned {
		if err := verifyIdle(r); err != nil {
			return err
		}
		it, err := readback(c, r, true)
		if err != nil {
			return err
		}
		if !it.FourAddr {
			return fmt.Errorf("pair fouraddr mismatch: %s", identity(it))
		}
		fmt.Printf("simultaneous {%s} admin=down unassociated=true\n", identity(it))
	}
	fmt.Println("held_pair=ready")
	if os.Args[3] == "associate" {
		return waitForJoin(ctx, c, owned)
	}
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
				it, err := readback(c, r, true)
				if err != nil {
					return err
				}
				if !it.FourAddr {
					return fmt.Errorf("held station mode changed: %s", identity(it))
				}
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(os.Args[0]), "stop")); err == nil {
				return nil
			}
		}
	}
}

func main() {
	entry := hold
	if len(os.Args) > 1 && os.Args[1] == "record-endpoint" {
		entry = recordEndpoint
	}
	if len(os.Args) > 1 && os.Args[1] == "leaf" {
		entry = holdLeaf
	}
	if len(os.Args) > 1 && os.Args[1] == "stop-leaf" {
		entry = stopLeafProcess
	}
	if err := entry(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
