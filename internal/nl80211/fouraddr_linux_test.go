//go:build linux

package nl80211

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestFourAddrDecisionsFromFreshReadback(t *testing.T) {
	on := Interface{HaveFourAddr: true, FourAddr: true}
	off := Interface{HaveFourAddr: true}
	for _, tc := range []struct {
		name                       string
		reads                      []Interface
		idleFails, setFails, valid bool
		want                       []string
	}{
		{"native on", []Interface{on}, false, false, true, []string{"read"}},
		{"QSDK confirms OFF then explicit SET ON", []Interface{off, off, on}, false, false, true, []string{"read", "idle", "read", "set", "read"}},
		{"missing mode", []Interface{{}}, false, false, false, []string{"read"}},
		{"malformed mode", []Interface{{HaveFourAddr: true, InvalidFourAddr: true}}, false, false, false, []string{"read"}},
		{"associated or occupied", []Interface{off}, true, false, false, []string{"read", "idle"}},
		{"identity changed before set", []Interface{off}, false, false, false, []string{"read", "idle", "read"}},
		{"refused set", []Interface{off, off}, false, true, false, []string{"read", "idle", "read", "set"}},
		{"ACK with OFF readback", []Interface{off, off, off}, false, false, false, []string{"read", "idle", "read", "set", "read"}},
		{"missing post-set confirmation", []Interface{off, off, {}}, false, false, false, []string{"read", "idle", "read", "set", "read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ops []string
			i := 0
			read := func() (Interface, error) {
				ops = append(ops, "read")
				if i >= len(tc.reads) {
					return Interface{}, errors.New("no matching station")
				}
				it := tc.reads[i]
				i++
				return it, nil
			}
			idle := func() error {
				ops = append(ops, "idle")
				if tc.idleFails {
					return errors.New("not free")
				}
				return nil
			}
			set := func() error {
				ops = append(ops, "set")
				if tc.setFails {
					return errors.New("rejected")
				}
				return nil
			}
			err := ensureFourAddr(read, idle, set)
			if (err == nil) != tc.valid || !reflect.DeepEqual(ops, tc.want) {
				t.Fatalf("err %v, operations %v", err, ops)
			}
		})
	}
}
func TestFourAddrIdentityAndDownState(t *testing.T) {
	r := Interface{Name: "cawds24", Ifindex: 325, Wiphy: 0, Type: InterfaceTypeStation, MAC: [6]byte{6, 3, 0x7f, 0x12, 0x15, 0x15}, HaveMAC: true}
	dev := &net.Interface{Name: r.Name, Index: r.Ifindex, HardwareAddr: r.MAC[:]}
	if !sameCreatedStation(r, r, dev, true) {
		t.Fatal("physical receipt rejected")
	}
	for _, mutate := range []func(*Interface){func(i *Interface) { i.Ifindex++ }, func(i *Interface) { i.Name = "foreign" }, func(i *Interface) { i.Wiphy++ }, func(i *Interface) { i.MAC[5]++ }, func(i *Interface) { i.Type = InterfaceTypeAP }, func(i *Interface) { i.HaveMAC = false }} {
		now := r
		mutate(&now)
		if sameCreatedStation(r, now, dev, false) {
			t.Fatalf("accepted replacement: %+v", now)
		}
	}
	dev.Flags = net.FlagUp
	if sameCreatedStation(r, r, dev, true) || !sameCreatedStation(r, r, dev, false) {
		t.Fatal("admin-UP mutation gate")
	}
	dev.Flags = 0
	dev.HardwareAddr = net.HardwareAddr{6, 4, 9, 1, 2, 3}
	if sameCreatedStation(r, r, dev, true) {
		t.Fatal("mismatching netdev MAC")
	}
}

// A disposable guest supplies one otherwise unused simulated PHY. Start with
// a genuinely three-address station to exercise the QSDK OFF -> SET -> ON
// branch on a real kernel, then close the creating socket before revalidation.
func TestHwsimPersistentFourAddrTransition(t *testing.T) {
	phyName := os.Getenv("CAMESHD_TEST_FOURADDR_HWSIM_PHY")
	if phyName == "" {
		t.Skip("requires a disposable hwsim PHY")
	}
	phy, err := strconv.Atoi(strings.TrimPrefix(phyName, "phy"))
	if err != nil || phy < 0 || phyName != "phy"+strconv.Itoa(phy) {
		t.Fatal("invalid test PHY")
	}
	driver, err := os.Readlink(filepath.Join("/sys/class/ieee80211", phyName, "device/driver"))
	if err != nil || filepath.Base(driver) != "mac80211_hwsim" {
		t.Fatalf("expected hwsim: %s, %v", driver, err)
	}
	c, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, _, err := c.createInterfaceReceipt(phy, "wtest4addr", InterfaceTypeStation, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := RemoveIdleCreatedStation(r, true); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	}()
	read := func() (Interface, error) { return c.createdStation(r, true) }
	before, err := read()
	if err != nil || !before.HaveFourAddr || before.FourAddr || before.InvalidFourAddr {
		t.Fatalf("expected explicit OFF: %+v, %v", before, err)
	}
	sets := 0
	err = ensureFourAddr(read, func() error { return idleStation(r) }, func() error { sets++; return c.EnableStationFourAddr(r.Ifindex) })
	if err != nil || sets != 1 {
		t.Fatalf("SET requests=%d, err=%v", sets, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := ReadCreatedStation(r)
	if err != nil || !after.FourAddr || !after.HaveFourAddr || after.InvalidFourAddr {
		t.Fatalf("station disappeared or reverted after socket close: %+v, %v", after, err)
	}
	if _, err := NewPersistentFourAddrStation(phy, r.Name); err == nil {
		t.Fatal("name collision unexpectedly succeeded")
	}
	if _, err := ReadCreatedStation(r); err != nil {
		t.Fatalf("colliding NEW removed first station: %v", err)
	}
}
