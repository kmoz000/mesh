//go:build linux

// A one-shot driver for the production route failover manager in a netns lab.
package main

import (
	"flag"
	"fmt"
	"os"

	"wantasticmesh/internal/routefailover"
)

func main() {
	target := flag.String("target", "", "selected interface")
	single := flag.String("single", "sta0", "configured single-link interface")
	host := flag.String("service-host", "", "dedicated IPv4 host route instead of default")
	flag.Parse()
	m, err := routefailover.NewLinuxOwner(routefailover.Config{
		MLO: "mld0", Single: *single, Address: "10.98.98.2/30", Gateway: "10.98.98.1", Metric: 100, ServiceHost: *host,
	})
	if err == nil {
		defer m.Close()
		var changed bool
		changed, err = m.Reconcile(*target)
		if err == nil && changed && *host != "" {
			var owner string
			owner, err = m.InspectOwner()
			if err == nil && owner != *target {
				err = fmt.Errorf("unexpected service owner %q", owner)
			}
			if err == nil {
				err = (routefailover.LinuxOps{}).AnnounceAddress(owner, m.Config().Address)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("selected=" + m.Selected())
}
