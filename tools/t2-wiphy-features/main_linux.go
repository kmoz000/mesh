// t2-wiphy-features reads the feature flags governing the trial radio.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"wantasticmesh/internal/nl80211"
)

func run(name string) error {
	if _, err := net.InterfaceByName(name); err != nil {
		return err
	}
	path, err := filepath.EvalSymlinks("/sys/class/net/" + name + "/phy80211")
	if err != nil {
		return err
	}
	phy, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(path), "phy"))
	if err != nil {
		return err
	}
	c, err := nl80211.Open()
	if err != nil {
		return err
	}
	defer c.Close()
	flags, err := c.WiphyFeatures(phy)
	if err != nil {
		return err
	}
	const macOnCreate = 1 << 27
	return json.NewEncoder(os.Stdout).Encode(struct {
		Interface   string `json:"interface"`
		PHY         int    `json:"phy"`
		Flags       string `json:"feature_flags"`
		MACOnCreate bool   `json:"mac_on_create"`
	}{name, phy, fmt.Sprintf("%#08x", flags), flags&macOnCreate != 0})
}
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: t2-wiphy-features INTERFACE")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
