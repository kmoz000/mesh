//go:build linux

// uplink-lab runs the production bridge selector against explicit Linux
// interfaces. It is used by tools/uplink-lab.sh in an isolated namespace.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"wantasticmesh/internal/uplink"
)

type loggingHealthOps struct{ uplink.LinuxOps }

func (o loggingHealthOps) WiredReachable(bridge, wired, target string) (bool, error) {
	ok, err := o.LinuxOps.WiredReachable(bridge, wired, target)
	fmt.Fprintf(os.Stderr, "%s wired_health=%t err=%v\n", time.Now().Format(time.RFC3339Nano), ok, err)
	return ok, err
}

func main() {
	bridge := flag.String("bridge", "", "LAN bridge")
	wired := flag.String("wired", "", "dedicated wired uplink")
	mesh := flag.String("mesh", "", "simulated associated 4-address station")
	healthTarget := flag.String("health-target", "", "on-link wired ARP target, or auto for bridge default gateway")
	logHealth := flag.Bool("log-health", false, "log each wired health sample")
	healthOnce := flag.Bool("health-once", false, "run one wired target probe without bridge mutation")
	duration := flag.Duration("duration", 20*time.Second, "run time")
	flag.Parse()
	if *healthOnce {
		ok, err := (uplink.LinuxOps{}).WiredReachable(*bridge, *wired, *healthTarget)
		fmt.Printf("wired_health=%t err=%v\n", ok, err)
		if err != nil {
			os.Exit(1)
		}
		return
	}
	var ops uplink.Ops = uplink.LinuxOps{}
	if *logHealth {
		ops = loggingHealthOps{}
	}
	m, err := uplink.New(uplink.Config{Bridge: *bridge, Wired: *wired, Mesh: *mesh, WiredHealthTarget: *healthTarget}, ops)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer func() {
		if err := m.Restore(); err != nil {
			fmt.Fprintln(os.Stderr, "restore:", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	end := time.NewTimer(*duration)
	defer end.Stop()
	for {
		select {
		case <-stop:
			return
		case <-end.C:
			return
		case <-ticker.C:
			selected, changed, err := m.Reconcile(true)
			if err != nil {
				fmt.Fprintln(os.Stderr, "reconcile:", err)
			} else if changed {
				fmt.Printf("%s selected=%s\n", time.Now().Format(time.RFC3339Nano), selected)
			}
		}
	}
}
