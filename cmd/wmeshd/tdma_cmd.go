//go:build linux

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"wantasticmesh/internal/ptmp"
)

func runTDMA(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: tdma <status|plan|apply|reset> ...")
	}
	switch args[0] {
	case "status":
		return tdmaStatus(args[1:])
	case "plan":
		return tdmaPlan(args[1:], false)
	case "apply", "activate":
		if !envEnabled("WMESH_TDMA_APPLY_EXPERIMENTAL") {
			return errors.New("tdma weight writes require WMESH_TDMA_APPLY_EXPERIMENTAL=1")
		}
		return tdmaPlan(args[1:], true)
	case "reset", "disable":
		if !envEnabled("WMESH_TDMA_APPLY_EXPERIMENTAL") {
			return errors.New("tdma weight writes require WMESH_TDMA_APPLY_EXPERIMENTAL=1")
		}
		return tdmaReset(args[1:])
	default:
		return fmt.Errorf("unknown tdma action %q", args[0])
	}
}

func tdmaInterfaces(v string) []string { return splitInterfaces(v) }

func tdmaStatus(args []string) error {
	fs := flag.NewFlagSet("tdma status", flag.ContinueOnError)
	interfaces := fs.String("interfaces", "", "comma-separated AP interfaces; empty discovers all hostapd APs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	samples, ifaces, err := ptmp.Collect("/", tdmaInterfaces(*interfaces))
	if err != nil {
		return err
	}
	fmt.Printf("PTMP scheduler visibility: interfaces=%d stations=%d\n", len(ifaces), len(samples))
	for _, s := range samples {
		weight := "unsupported/unreported"
		if s.HaveWeight {
			weight = fmt.Sprintf("%d", s.CurrentWeight)
		}
		fmt.Printf("  if=%s sta=%s signal=%ddBm rx=%.1fM tx=%.1fM inactive=%dms weight=%s\n",
			s.Interface, ptmp.FormatMAC(s.MAC), s.SignalDBm,
			float64(s.RXRate100Kbps)/10, float64(s.TXRate100Kbps)/10, s.InactiveMs, weight)
	}
	return nil
}

func tdmaPlan(args []string, apply bool) error {
	fs := flag.NewFlagSet("tdma plan", flag.ContinueOnError)
	interfaces := fs.String("interfaces", "", "comma-separated AP interfaces; empty discovers all hostapd APs")
	sampleMs := fs.Int("sample-ms", 1000, "counter sampling interval, 250..10000 ms")
	minWeight := fs.Uint("min", 64, "minimum station weight")
	baseWeight := fs.Uint("base", 256, "neutral mean station weight")
	maxWeight := fs.Uint("max", 1024, "maximum station weight")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *sampleMs < 250 || *sampleMs > 10000 || *minWeight == 0 || *maxWeight > 65535 || *minWeight > *baseWeight || *baseWeight > *maxWeight {
		return errors.New("invalid sample/weight bounds; require min <= base <= max <= 65535")
	}
	if apply && os.Geteuid() != 0 {
		return errors.New("tdma apply needs root")
	}
	names := tdmaInterfaces(*interfaces)
	previous, _, err := ptmp.Collect("/", names)
	if err != nil {
		return err
	}
	time.Sleep(time.Duration(*sampleMs) * time.Millisecond)
	current, ifaces, err := ptmp.Collect("/", names)
	if err != nil {
		return err
	}
	cfg := ptmp.Config{MinWeight: uint16(*minWeight), BaseWeight: uint16(*baseWeight), MaxWeight: uint16(*maxWeight),
		IdleAfterMs: 5000, HysteresisPct: 8, MaxStepPct: 25}
	plan := ptmp.Plan(previous, current, cfg)
	fmt.Printf("enhanced PTMP plan: interfaces=%d stations=%d sample=%dms apply=%v\n", len(ifaces), len(plan), *sampleMs, apply)
	for _, a := range plan {
		fmt.Printf("  if=%s sta=%s weight=%d->%d active=%v demand=%d efficiency=%d reliability=%d rate_source=%s rate_100kbps=%d tx_bytes=%d rx_bytes=%d tx_phy_100kbps=%d rx_phy_100kbps=%d\n",
			a.Interface, ptmp.FormatMAC(a.MAC), a.OldWeight, a.Weight, a.Active, a.Demand, a.Efficiency, a.Reliability, a.EfficiencySource, a.EfficiencyRate100Kbps,
			a.TXBytes, a.RXBytes, a.TXRate100Kbps, a.RXRate100Kbps)
	}
	if apply && len(plan) > 0 {
		writes, err := ptmp.Apply(plan)
		if err != nil {
			return err
		}
		fmt.Printf("applied and read back successfully (%d changed); daemon writes require UCI tdma=1 and tdma_apply_experimental=1\n", writes)
	}
	return nil
}

func tdmaReset(args []string) error {
	fs := flag.NewFlagSet("tdma reset", flag.ContinueOnError)
	interfaces := fs.String("interfaces", "", "comma-separated AP interfaces; empty discovers all hostapd APs")
	weight := fs.Uint("weight", 256, "neutral weight to restore")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *weight == 0 || *weight > 65535 {
		return errors.New("invalid reset arguments")
	}
	if os.Geteuid() != 0 {
		return errors.New("tdma reset needs root")
	}
	if err := ptmp.Reset("/", tdmaInterfaces(strings.TrimSpace(*interfaces)), uint16(*weight)); err != nil {
		return err
	}
	fmt.Printf("restored neutral airtime weight %d\n", *weight)
	return nil
}
