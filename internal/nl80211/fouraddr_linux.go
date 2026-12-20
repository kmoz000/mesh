//go:build linux

package nl80211

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// NewPersistentFourAddrStation creates a normal station, persisting after
// the command socket closes. Its positive creation receipt scopes all later
// operations. QSDK may accept NEW_INTERFACE with 4addr=1 but report it OFF.
func NewPersistentFourAddrStation(phy int, name string) (Interface, error) {
	c, err := Open()
	if err != nil {
		return Interface{}, err
	}
	defer c.Close()
	return c.newPersistentFourAddrStation(phy, name)
}

func (c *Client) newPersistentFourAddrStation(phy int, name string) (Interface, error) {
	r, mac, err := c.createInterfaceReceipt(phy, name, nl80211IftypeStation, true, false)
	if err != nil {
		// A complete matching creation reply can precede a lost ACK. An
		// error without that reply gives no authority over a namesake.
		if r.Ifindex > 0 && r.Name == name && r.Wiphy == phy && r.Type == InterfaceTypeStation &&
			r.HaveMAC && r.MAC == mac && mac != [6]byte{} && mac[0]&1 == 0 {
			err = errors.Join(err, c.removeIdleStation(r, true))
		}
		return Interface{}, err
	}
	if !r.HaveMAC || r.MAC != mac {
		return Interface{}, ErrMalformed
	}
	read := func() (Interface, error) { return c.createdStation(r, true) }
	if err := ensureFourAddr(read, func() error { return idleStation(r) }, func() error { return c.EnableStationFourAddr(r.Ifindex) }); err != nil {
		// Even when SET was rejected, delete only this still-idle station.
		return Interface{}, errors.Join(err, c.removeIdleStation(r, true))
	}
	return r, nil
}

// A fresh GET, never the NEW or SET acknowledgement, determines effective
// mode. GET errors, absent attributes and malformed values are ambiguous.
func ensureFourAddr(read func() (Interface, error), idle, enable func() error) error {
	before, err := read()
	if err != nil {
		return err
	}
	if !before.HaveFourAddr || before.InvalidFourAddr {
		return errors.New("nl80211: station four-address mode unreported or malformed")
	}
	if before.FourAddr {
		return nil
	}
	if err := idle(); err != nil {
		return err
	}
	// Recheck identity/down state after the association read and just before
	// the index-addressed SET. There is no retry or fallback after refusal.
	before, err = read()
	if err != nil {
		return err
	}
	if !before.HaveFourAddr || before.InvalidFourAddr {
		return errors.New("nl80211: station four-address mode changed during inspection")
	}
	if !before.FourAddr {
		if err := enable(); err != nil {
			return fmt.Errorf("nl80211: enable four-address station: %w", err)
		}
	}
	after, err := read()
	if err != nil {
		return err
	}
	if !after.HaveFourAddr || after.InvalidFourAddr || !after.FourAddr {
		return errors.New("nl80211: station did not confirm four-address mode")
	}
	return nil
}

func sameCreatedStation(r, current Interface, dev *net.Interface, down bool) bool {
	return r.Ifindex > 0 && r.Ifindex == current.Ifindex && r.Name == current.Name && r.Wiphy == current.Wiphy &&
		r.Type == InterfaceTypeStation && current.Type == r.Type && r.HaveMAC && current.HaveMAC &&
		r.MAC != [6]byte{} && r.MAC[0]&1 == 0 && r.MAC == current.MAC && dev != nil &&
		dev.Name == r.Name && dev.Index == r.Ifindex && bytes.Equal(dev.HardwareAddr, r.MAC[:]) && (!down || dev.Flags&net.FlagUp == 0)
}

func (c *Client) createdStation(r Interface, down bool) (Interface, error) {
	var current Interface
	err := c.execute(c.family, nl80211CmdGetIf, 0, nlmFRequest, false, false, []attribute{u32attr(nl80211AttrIfindex, uint32(r.Ifindex))}, func(cmd uint8, attrs []byte) error {
		var ok bool
		var parseErr error
		current, ok, parseErr = parseInterface(attrs)
		if parseErr != nil || !ok || cmd != nl80211CmdNewIf {
			return ErrMalformed
		}
		return nil
	})
	if err != nil {
		return Interface{}, err
	}
	dev, err := net.InterfaceByIndex(r.Ifindex)
	if err != nil {
		return Interface{}, err
	}
	if !sameCreatedStation(r, current, dev, down) {
		return Interface{}, fmt.Errorf("nl80211: station %s no longer matches its creation receipt", r.Name)
	}
	return current, nil
}

// ReadCreatedStation matches the original name, ifindex, MAC, wiphy and
// station type in both the wireless and netdevice readbacks.
func ReadCreatedStation(r Interface) (current Interface, err error) {
	err = withClient(func(c *Client) error { current, err = c.createdStation(r, false); return err })
	return
}

func idleStation(r Interface) error {
	for _, path := range []string{filepath.Join("/sys/class/net", r.Name, "master"), filepath.Join("/var/run/wpa_supplicant", r.Name)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("nl80211: station %s attached or occupancy unknown", r.Name)
		}
	}
	dev, err := net.InterfaceByIndex(r.Ifindex)
	if err != nil {
		return err
	}
	addrs, err := dev.Addrs()
	if err != nil || len(addrs) != 0 {
		return errors.New("nl80211: station addresses present or unavailable")
	}
	tool, err := exec.LookPath("iw")
	if err != nil {
		for _, path := range []string{"/usr/sbin/iw", "/usr/bin/iw", "/sbin/iw", "/bin/iw"} {
			if info, e := os.Stat(path); e == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
				tool = path
				break
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tool, "dev", r.Name, "link").Output()
	if err != nil || strings.TrimSpace(string(out)) != "Not connected." {
		return errors.New("nl80211: station is associated or association state unavailable")
	}
	return nil
}

func (c *Client) removeIdleStation(r Interface, down bool) error {
	if _, err := c.createdStation(r, down); err != nil {
		return err
	}
	if err := idleStation(r); err != nil {
		return err
	}
	if _, err := c.createdStation(r, down); err != nil {
		return err
	}
	return c.DeleteInterface(r.Ifindex)
}

func RemoveIdleCreatedStation(r Interface, down bool) error {
	return withClient(func(c *Client) error { return c.removeIdleStation(r, down) })
}
