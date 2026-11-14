//go:build linux

package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"wantasticmesh/internal/meshpoint"
	"wantasticmesh/internal/wmproto"
)

func runMesh(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mesh <form|status|down> ...")
	}
	switch args[0] {
	case "form":
		return meshForm(args[1:])
	case "status":
		return meshStatus(args[1:])
	case "down":
		return meshDown(args[1:])
	default:
		return fmt.Errorf("unknown mesh action %q (want form|status|down)", args[0])
	}
}

func meshPassword(masterHex, password, passwordFile string) (string, error) {
	set := 0
	for _, v := range []string{masterHex, password, passwordFile} {
		if v != "" {
			set++
		}
	}
	if set != 1 {
		return "", errors.New("exactly one of -net, -key, -key-file is required")
	}
	if masterHex != "" {
		master, err := hex.DecodeString(masterHex)
		if err != nil {
			return "", fmt.Errorf("-net: %w", err)
		}
		defer func() {
			for i := range master {
				master[i] = 0
			}
		}()
		return wmproto.MeshPSK(master)
	}
	if password != "" {
		return password, nil
	}
	b, err := os.ReadFile(passwordFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func meshForm(args []string) error {
	fs := flag.NewFlagSet("mesh form", flag.ContinueOnError)
	radio := fs.String("radio", "", "radio netdev hosting the mesh vdev")
	ifname := fs.String("if", "wmesh0", "mesh vdev name")
	meshID := fs.String("id", "", "802.11s mesh ID (1..32 bytes)")
	freq := fs.Int("freq", 0, "fixed operating frequency in MHz")
	bridge := fs.String("bridge", "", "optional Linux bridge to attach, e.g. br-lan")
	forward := fs.Bool("forward", true, "enable in-kernel mesh forwarding")
	master := fs.String("net", "", "network master key (hex); mesh SAE key is derived")
	key := fs.String("key", "", "SAE password directly")
	keyFile := fs.String("key-file", "", "file containing SAE password")
	timeout := fs.Int("timeout", 20, "mesh-group activation timeout in seconds")
	globalCtrl := fs.String("global-ctrl", "", "global supplicant control socket")
	ctrlDir := fs.String("ctrl-dir", "", "per-interface supplicant control directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *radio == "" || *meshID == "" || *freq <= 0 {
		return errors.New("mesh form needs -radio, -id and -freq")
	}
	if os.Geteuid() != 0 {
		return errors.New("mesh form needs root")
	}
	password, err := meshPassword(*master, *key, *keyFile)
	if err != nil {
		return err
	}
	phy, err := meshpoint.PhyIndexOf(*radio)
	if err != nil {
		return fmt.Errorf("resolve phy for %s: %w", *radio, err)
	}
	cfg := meshpoint.Config{
		Phy: phy, IfName: *ifname, MeshID: *meshID, SAEPassword: password,
		FrequencyMHz: *freq, Forwarding: *forward, Bridge: *bridge,
		GlobalCtrl: *globalCtrl, CtrlDir: *ctrlDir,
	}
	group, err := meshpoint.Form(cfg, time.Duration(*timeout)*time.Second)
	if err != nil {
		return err
	}
	peers, _ := group.Peers()
	fmt.Printf("mesh active: if=%s phy=%d id=%q freq=%d forwarding=%v bridge=%q peers=%d\n",
		*ifname, phy, *meshID, *freq, *forward, *bridge, len(peers))
	for _, peer := range peers {
		fmt.Printf("  peer=%02x:%02x:%02x:%02x:%02x:%02x signal=%ddBm rx=%.1fMbit/s tx=%.1fMbit/s\n",
			peer.MAC[0], peer.MAC[1], peer.MAC[2], peer.MAC[3], peer.MAC[4], peer.MAC[5],
			peer.SignalDBm, peer.RxMbps(), peer.TxMbps())
	}
	return nil
}

func meshStatus(args []string) error {
	fs := flag.NewFlagSet("mesh status", flag.ContinueOnError)
	ifname := fs.String("if", "wmesh0", "mesh vdev name")
	globalCtrl := fs.String("global-ctrl", "", "global supplicant control socket")
	if err := fs.Parse(args); err != nil {
		return err
	}
	group, err := meshpoint.Attach(meshpoint.Config{IfName: *ifname, GlobalCtrl: *globalCtrl})
	if err != nil {
		return err
	}
	defer group.Detach()
	active, err := group.Active()
	if err != nil {
		return err
	}
	peers, peerErr := group.Peers()
	if peerErr != nil {
		return peerErr
	}
	fmt.Printf("%s: active=%v peers=%d\n", *ifname, active, len(peers))
	for _, p := range peers {
		fmt.Printf("  %02x:%02x:%02x:%02x:%02x:%02x signal=%ddBm inactive=%dms\n",
			p.MAC[0], p.MAC[1], p.MAC[2], p.MAC[3], p.MAC[4], p.MAC[5], p.SignalDBm, p.InactiveMs)
	}
	return nil
}

func meshDown(args []string) error {
	fs := flag.NewFlagSet("mesh down", flag.ContinueOnError)
	ifname := fs.String("if", "wmesh0", "mesh vdev name")
	bridge := fs.String("bridge", "", "bridge from which to detach")
	globalCtrl := fs.String("global-ctrl", "", "global supplicant control socket")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("mesh down needs root")
	}
	if err := meshpoint.Remove(meshpoint.Config{IfName: *ifname, Bridge: *bridge, GlobalCtrl: *globalCtrl}); err != nil {
		return err
	}
	fmt.Printf("%s torn down\n", *ifname)
	return nil
}
