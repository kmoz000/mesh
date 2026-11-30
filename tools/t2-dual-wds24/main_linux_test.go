package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"wantasticmesh/internal/nl80211"
)

// Exercise the OFF-to-ON branch on ordinary stations in an exclusively
// reserved synthetic radio. Production creation first requests 4addr=on.
func TestSetOnFreshDownPair(t *testing.T) {
	phyName := os.Getenv("CAMESH_TEST_WDS_HWSIM")
	if phyName == "" {
		t.Skip("requires an exclusively reserved hwsim radio")
	}
	p, err := strconv.Atoi(strings.TrimPrefix(phyName, "phy"))
	if err != nil || p < 0 || "phy"+strconv.Itoa(p) != phyName {
		t.Fatal("invalid PHY")
	}
	driver, err := filepath.EvalSymlinks("/sys/class/ieee80211/" + phyName + "/device/driver")
	if err != nil || filepath.Base(driver) != "mac80211_hwsim" {
		t.Fatalf("not hwsim: %s %v", driver, err)
	}
	c, err := nl80211.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var both []receipt
	for _, name := range []string{"cawds24", "cawds25"} {
		it, mac, err := c.NewOwnedInterface(p, name, nl80211.InterfaceTypeStation)
		if err != nil {
			t.Fatal(err)
		}
		r := receipt{it, net.HardwareAddr(mac[:])}
		before, err := readback(c, r, true)
		if err != nil || fourAddrState(before) != "off" {
			t.Fatalf("needs initial explicit off: %s %v", identity(before), err)
		}
		if err := prepare(c, r); err != nil {
			t.Fatal(err)
		}
		both = append(both, r)
	}
	if both[0].mac.String() == both[1].mac.String() {
		t.Fatal("duplicate MAC")
	}
	for _, r := range both {
		if err := verifyIdle(r); err != nil {
			t.Fatal(err)
		}
		it, err := readback(c, r, true)
		if err != nil || !it.FourAddr {
			t.Fatalf("simultaneous verification: %s %v", identity(it), err)
		}
	}
}
