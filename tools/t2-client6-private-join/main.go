//go:build linux

// Temporary, single-purpose helper for a guarded T2 client association.
// It derives the enrolled backhaul SAE password in memory and never prints it.
package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/wmproto"
)

const (
	iface      = "csta6"
	macFactory = "00:03:7f:12:1b:1b"
	macNative  = "06:03:7f:12:1b:1b"
	ap         = "02:03:7f:12:dd:df"
	global     = "/var/run/wpa_supplicantglobal"
)

var decimal = regexp.MustCompile(`^[0-9]+$`)

func main() {
	if len(os.Args) != 3 || os.Args[1] != "join" ||
		(os.Args[2] != macFactory && os.Args[2] != macNative) {
		os.Exit(2)
	}
	if err := join(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "private station join:", err)
		os.Exit(1)
	}
}

func join(mac string) (err error) {
	keyFile := "/etc/wmeshd/net.key"
	st, err := os.Lstat(keyFile)
	if err != nil {
		return errors.New("network key is unavailable")
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || owner.Uid != 0 {
		return errors.New("network key is not a private regular file")
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return errors.New("cannot read enrolled network key")
	}
	defer clear(raw)
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) != wmproto.KeySize*2 {
		return errors.New("unexpected network key encoding")
	}
	master := make([]byte, wmproto.KeySize)
	if _, err := hex.Decode(master, []byte(trimmed)); err != nil {
		return errors.New("invalid network key encoding")
	}
	defer clear(master)
	password, err := wmproto.BackhaulPSK(master)
	if err != nil {
		return errors.New("cannot derive backhaul credential")
	}

	addr, err := os.ReadFile("/sys/class/net/" + iface + "/address")
	if err != nil || strings.TrimSpace(string(addr)) != mac {
		return errors.New("temporary station MAC mismatch")
	}
	phy, err := os.Readlink("/sys/class/net/" + iface + "/phy80211")
	if err != nil || !strings.HasSuffix(phy, "/phy3") {
		return errors.New("temporary station PHY mismatch")
	}

	c, err := hostapd.Open(global)
	if err != nil {
		return errors.New("cannot open global supplicant")
	}
	defer c.Close()
	add := "INTERFACE_ADD " + iface + "\t\tnl80211\t/var/run/wpa_supplicant"
	if err := c.RequestOK(add, 3*time.Second); err != nil {
		return errors.New("supplicant did not adopt temporary VIF")
	}
	defer func() {
		if err != nil {
			_, _ = c.Request("INTERFACE_REMOVE "+iface, 2*time.Second)
		}
	}()
	request := func(command string) (string, error) {
		return c.Request("IFNAME="+iface+" "+command, 3*time.Second)
	}
	// Match the enrolled 6 GHz backhaul's per-interface H2E mode.  The
	// temporary interface is owned by this guarded trial, so this does not
	// change the production station or the supplicant's global setting.
	pwe, err := request("GET sae_pwe")
	if err != nil {
		return errors.New("cannot read temporary station SAE PWE mode")
	}
	pwe = strings.TrimSpace(pwe)
	fmt.Printf("private_sae_pwe_before=%s\n", pwe)
	if pwe == "0" {
		if reply, e := request("SET sae_pwe 2"); e != nil || strings.TrimSpace(reply) != "OK" {
			return errors.New("temporary station rejected production H2E mode")
		}
	} else if pwe != "2" {
		return errors.New("unexpected temporary SAE PWE mode")
	}
	if reply, e := request("GET sae_pwe"); e != nil || strings.TrimSpace(reply) != "2" {
		return errors.New("temporary station H2E mode readback mismatch")
	}
	fmt.Println("private_sae_pwe_after=2")
	result, err := request("ADD_NETWORK")
	if err != nil {
		return errors.New("ADD_NETWORK failed")
	}
	id := strings.TrimSpace(result)
	if !decimal.MatchString(id) {
		return errors.New("ADD_NETWORK returned no ID")
	}
	commands := []string{
		"SET_NETWORK " + id + " ssid \"wmesh-bh\"",
		"SET_NETWORK " + id + " key_mgmt SAE",
		"SET_NETWORK " + id + " sae_password \"" + password + "\"",
		"SET_NETWORK " + id + " ieee80211w 2",
		"SET_NETWORK " + id + " proto RSN",
		"SET_NETWORK " + id + " pairwise CCMP",
		"SET_NETWORK " + id + " group CCMP",
		"SET_NETWORK " + id + " bssid " + ap,
		"SET_NETWORK " + id + " scan_freq 6595",
		"SET_NETWORK " + id + " freq_list 6595",
		"ENABLE_NETWORK " + id,
	}
	for _, command := range commands {
		reply, e := request(command)
		if e != nil || strings.TrimSpace(reply) != "OK" {
			return errors.New("temporary SAE profile rejected") // never print a command containing the key
		}
	}
	for tries := 0; tries < 20; tries++ {
		status, e := request("STATUS")
		if e == nil {
			fmt.Printf("private_status_sample=%d state=%s bssid=%s freq=%s akm=%s\n", tries,
				value(status, "wpa_state"), value(status, "bssid"), value(status, "freq"), value(status, "key_mgmt"))
		}
		if e == nil && value(status, "wpa_state") == "COMPLETED" && value(status, "id") == id &&
			value(status, "bssid") == ap && value(status, "address") == mac && value(status, "key_mgmt") == "SAE" &&
			value(status, "freq") == "6595" {
			fmt.Printf("private_join=completed ifname=%s mac=%s bssid=%s freq=6595 akm=SAE profile=%s\n", iface, mac, ap, id)
			return nil
		}
		time.Sleep(time.Second)
	}
	return errors.New("temporary station did not complete exact SAE association")
}

func value(status, key string) string {
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, key+"=") {
			return strings.TrimSpace(strings.TrimPrefix(line, key+"="))
		}
	}
	return ""
}
