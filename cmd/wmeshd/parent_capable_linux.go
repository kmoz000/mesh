//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"wantasticmesh/internal/backhaul"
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
	case "root":
		bindings := fs.String("bindings", "", "boot-scoped station binding file")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return errors.New("invalid root preflight arguments")
		}
		_, err := loadRootStationBindings(*bindings)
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
