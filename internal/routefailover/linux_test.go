//go:build linux

package routefailover

import "testing"

func TestParseHostRoutesAcceptsOnlyPlainMainRoute(t *testing.T) {
	const host = "198.18.20.1"
	for _, line := range []string{
		"198.18.20.1 via 10.98.98.1 dev mld0 metric 100",
		"198.18.20.1 via 10.98.98.1 dev mld0 proto boot metric 100 linkdown",
		"198.18.20.1/32 via 10.98.98.1 dev mld0 table main metric 100",
	} {
		routes, err := parseHostRoutes(host, line+"\n")
		if err != nil || len(routes) != 1 || routes[0] != (Route{Gateway: "10.98.98.1", Device: "mld0", Metric: 100}) {
			t.Fatalf("plain host route rejected: %q routes=%+v err=%v", line, routes, err)
		}
	}
}

func TestParseHostRoutesRejectsForeignOwnershipAttributes(t *testing.T) {
	const host = "198.18.20.1"
	for _, line := range []string{
		"198.18.20.2 via 10.98.98.1 dev mld0 metric 100",
		"198.18.20.1 via 10.98.98.1 dev mld0 proto bgp metric 100",
		"198.18.20.1 via 10.98.98.1 dev mld0 proto dhcp metric 100",
		"198.18.20.1 via 10.98.98.1 dev mld0 metric 100 mtu 1400",
		"198.18.20.1 via 10.98.98.1 dev mld0 metric 100 advmss 1360",
		"198.18.20.1 via 10.98.98.1 dev mld0 metric 100 expires 20sec",
		"198.18.20.1 via 10.98.98.1 dev mld0 metric 100 src 10.98.98.2",
		"198.18.20.1 via 10.98.98.1 dev mld0 table 211 metric 100",
		"198.18.20.1 via 10.98.98.1 dev mld0 metric 100 metric 200",
		"198.18.20.1 via 10.98.98.1 dev mld0",
	} {
		if _, err := parseHostRoutes(host, line+"\n"); err == nil {
			t.Fatalf("foreign host route accepted: %q", line)
		}
	}
}
