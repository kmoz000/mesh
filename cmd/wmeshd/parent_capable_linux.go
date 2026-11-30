//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/wmproto"
)

// runParentCapable is read-only. The capable OpenWrt profile calls it before
// enabling parent actors so malformed static proof does not prevent the normal
// daemon from starting. The actual actor repeats these checks at startup and
// still requires runtime forwarding, association and parent-side proof.
func runParentCapable(args []string) error {
	if len(args) == 0 {
		return errors.New("parent-capable requires root or relay")
	}
	fs := flag.NewFlagSet("parent-capable "+args[0], flag.ContinueOnError)
	fs.SetOutput(discardFlagErrors{})
	switch args[0] {
	case "source":
		root := fs.String("root-ip", "", "explicit root service IPv4")
		ifname := fs.String("station-if", "", "intended live backhaul station")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return errors.New("invalid source discovery arguments")
		}
		source, err := discoverParentSource(context.Background(), *root, *ifname, liveParentSourceProbe())
		if err != nil {
			return err
		}
		fmt.Println(source)
		return nil
	case "root":
		bindings := fs.String("bindings", "", "boot-scoped station binding file")
		admin := fs.String("admin-bindings", "", "persistent administrative station binding file")
		agents := fs.String("agents", "", "root authorized agent keystore")
		netHex := fs.String("net", "", "network ID")
		idHex := fs.String("id", "", "root node ID")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return errors.New("invalid root preflight arguments")
		}
		if (*bindings == "") == (*admin == "") {
			return errors.New("root preflight requires exactly one binding source")
		}
		if *bindings != "" {
			_, err := loadRootStationBindings(*bindings)
			return err
		}
		var network wmproto.NetworkID
		if err := parseHexInto(network[:], *netHex, "-net"); err != nil {
			return err
		}
		self, err := resolveID(*idHex)
		if err != nil {
			return err
		}
		ctrl, err := controller.New(network, self, nil)
		if err != nil {
			return err
		}
		if err := loadAgents(ctrl, *agents); err != nil {
			return err
		}
		_, err = loadAdminRootStationBindings(*admin, network, self, ctrl)
		return err
	case "relay":
		source := fs.String("source-ip", "", "backhaul source IP")
		root := fs.String("root-ip", "", "root service IP")
		ifname := fs.String("station-if", "", "backhaul station interface")
		measure := fs.String("measure-ip", "", "optional service measurement IP")
		port := fs.Int("measure-port", 8080, "service measurement port")
		path := fs.String("measure-path", "/probe.bin", "immutable measurement path")
		bytes := fs.Uint("measure-bytes", 1048576, "measurement response bytes")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return errors.New("invalid relay preflight arguments")
		}
		if _, err := backhaul.NewLinuxParentForwardVerifier(*source, *root); err != nil {
			return fmt.Errorf("invalid source/root forwarding witness: %w", err)
		}
		if *measure != "" {
			if *port < 1 || *port > 65535 || *bytes > uint(backhaul.MaxParentSampleBytes) {
				return errors.New("invalid measurement port or size")
			}
			_, err := backhaul.NewLinuxParentServiceSampler(*source, *measure, *ifname,
				uint16(*port), *path, uint32(*bytes),
				func(context.Context) (backhaul.ParentAssociation, error) {
					return backhaul.ParentAssociation{}, backhaul.ErrParentTrialInvalid
				})
			if err != nil {
				return fmt.Errorf("invalid measurement endpoint: %w", err)
			}
		}
		return nil
	default:
		return errors.New("parent-capable requires root or relay")
	}
}

type discardFlagErrors struct{}

func (discardFlagErrors) Write(p []byte) (int, error) { return len(p), nil }
