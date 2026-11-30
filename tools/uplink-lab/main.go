//go:build linux

// uplink-lab runs the production bridge selector against explicit Linux
// interfaces. It is used by tools/uplink-lab.sh in an isolated namespace.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"wantasticmesh/internal/transport"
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
	nativePHY := flag.Int("mesh-phy", -1, "verify the live four-address station on this wiphy before each mesh handoff")
	verifyNative := flag.Bool("verify-native", false, "only verify the live station and exit")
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
	linuxOps := uplink.LinuxOps{}
	if *nativePHY >= 0 {
		linuxOps.NativeStationPHY = nativePHY
	}
	if *verifyNative {
		sta, err := net.InterfaceByName(*mesh)
		if err == nil {
			err = uplink.VerifyNativeStation(sta, *nativePHY)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("mesh=%s ifindex=%d phy=%d fouraddr=true\n", sta.Name, sta.Index, *nativePHY)
		return
	}
	var ops uplink.Ops = linuxOps
	if *logHealth {
		ops = loggingHealthOps{linuxOps}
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
	if err := runSelector(m, *duration); err != nil {
		fmt.Fprintln(os.Stderr, "selector:", err)
	}
}

func runSelector(m *uplink.Manager, duration time.Duration) error {
	loop := transport.NewLoop(500 * time.Millisecond)
	defer loop.Close()
	// signalfd covers the loop thread. Go may deliver a process-directed
	// SIGTERM on another thread; retain signal.Notify and wake ppoll on either.
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(stop)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
			_, _ = w.Write([]byte{1})
		case <-done:
		}
	}()
	loop.Add(int(r.Fd()), loop.Stop)
	end := time.Now().Add(duration)
	reconcile := func(loss bool) {
		if !time.Now().Before(end) {
			return
		}
		fn := m.Reconcile
		if loss {
			fn = m.CarrierLoss
		}
		selected, changed, err := fn(true)
		if err != nil {
			fmt.Fprintln(os.Stderr, "reconcile:", err)
		} else if changed {
			fmt.Printf("%s selected=%s\n", time.Now().Format(time.RFC3339Nano), selected)
		}
	}
	closeEvents, err := uplink.ListenWiredLoss(loop, m.Config().Wired, func() {
		fmt.Fprintf(os.Stderr, "%s wired_carrier_loss=%s\n", time.Now().Format(time.RFC3339Nano), m.Config().Wired)
		reconcile(true)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "wired carrier events unavailable, continuing with polling:", err)
	} else {
		defer closeEvents()
	}
	return loop.Run(time.Now, end, func(time.Time) { reconcile(false) })
}
