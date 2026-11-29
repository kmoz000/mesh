package iproute

import "testing"

func TestFallbackCannotUseCompetingBridgePort(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	correct := mac + " dev wmbh0 master br-lan\n"
	for _, output := range []string{"", mac + " dev wmmld0 master br-lan", correct + mac + " dev wmmld0 master br-lan", mac + " dev wmbh0 master br-lan permanent"} {
		if uniqueBridgePort(output, mac, "br-lan", "wmbh0") {
			t.Fatalf("ambiguous fallback passed: %q", output)
		}
	}
	if got := neighborMAC("10.98.98.2 lladdr "+mac+" FAILED", "10.98.98.2"); got != "" {
		t.Fatal("failed neighbor accepted")
	}
}

func TestBridgeEgressFollowsExactlyOneNextHop(t *testing.T) {
	for _, tc := range []struct {
		name, source, destination, via, neigh string
		want                                  bool
	}{
		{"direct", "192.0.2.2", "192.0.2.1", "", "192.0.2.1", true},
		{"gateway", "192.0.2.2", "198.51.100.7", " via 192.0.2.1", "192.0.2.1", true},
		{"IPv6 gateway", "2001:db8::2", "2001:db8:1::9", " via fe80::1", "fe80::1", true},
		{"wrong neighbor", "192.0.2.2", "198.51.100.7", " via 192.0.2.1", "198.51.100.7", false},
		{"duplicate next hop", "192.0.2.2", "198.51.100.7", " via 192.0.2.1 via 192.0.2.1", "192.0.2.1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := tc.destination + tc.via + " dev br0 src " + tc.source
			const mac = "02:01:02:03:04:05"
			run := func(name string, args ...string) ([]byte, error) {
				switch name {
				case "ip":
					if len(args) != 7 || args[1] != "neigh" || args[6] != "br0" || args[4] != tc.neigh {
						return nil, nil
					}
					return []byte(tc.neigh + " lladdr " + mac + " REACHABLE"), nil
				case "bridge":
					return []byte(mac + " dev mesh0 master br0"), nil
				default:
					t.Fatal(name)
					return nil, nil
				}
			}
			if got := BridgeEgress(lookup, tc.source, tc.destination, "br0", "mesh0", run); got != tc.want {
				t.Errorf("bridge egress=%v want=%v", got, tc.want)
			}
		})
	}
}
