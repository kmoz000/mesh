// clientpath-sim runs the deterministic synthetic client path model.
// It does not measure Wi-Fi hardware, client roaming, or QSDK behavior.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"wantasticmesh/internal/sim"
)

func main() {
	c := sim.DefaultClientPathConfig()
	flag.Int64Var(&c.Seed, "seed", c.Seed, "deterministic jitter seed")
	flag.Int64Var(&c.TrafficDurationUS, "duration-us", c.TrafficDurationUS, "synthetic traffic duration in microseconds")
	flag.Int64Var(&c.PacketIntervalUS, "interval-us", c.PacketIntervalUS, "synthetic packet interval in microseconds")
	flag.Int64Var(&c.HandoffAtUS, "handoff-at-us", c.HandoffAtUS, "synthetic handoff start in microseconds")
	flag.Int64Var(&c.RoamPauseUS, "roam-pause-us", c.RoamPauseUS, "synthetic roaming pause in microseconds")
	flag.Int64Var(&c.PerHopDelayUS, "hop-delay-us", c.PerHopDelayUS, "one-way propagation delay per synthetic hop in microseconds")
	flag.Int64Var(&c.JitterUS, "jitter-us", c.JitterUS, "seeded plus/minus propagation jitter in microseconds")
	flag.Int64Var(&c.PacketBytes, "packet-bytes", c.PacketBytes, "synthetic packet bytes")
	flag.Int64Var(&c.CapacityMbps, "capacity-mbps", c.CapacityMbps, "service capacity of each synthetic hop")
	flag.IntVar(&c.QueuePackets, "queue-packets", c.QueuePackets, "maximum in-service and queued packets per hop")
	flag.IntVar(&c.RoamBufferPackets, "roam-buffer-packets", c.RoamBufferPackets, "client packets buffered during roaming pause")
	output := flag.String("output", "", "write JSON to file instead of stdout")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	r, err := sim.RunClientPath(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b = append(b, '\n')
	if *output != "" {
		if err := os.WriteFile(*output, b, 0644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	_, _ = os.Stdout.Write(b)
}
