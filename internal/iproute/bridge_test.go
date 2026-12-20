package iproute

import "testing"

func TestFallbackCannotUseCompetingBridgePort(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	correct := mac + " dev wmbh0 master br-lan\n"
	for _, output := range []string{"", mac + " dev wmmld0 master br-lan", correct + mac + " dev wmmld0 master br-lan", mac + " dev wmbh0 master br-lan permanent"} {
		if _, valid := lookupBridgePort(output, mac, "br-lan", "wmbh0"); valid {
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

func TestResolveBridgeEgressSolicitsOnlyAbsentEvidence(t *testing.T) {
	const mac = "02:00:00:00:00:03"
	const goodNeighbor = "192.0.2.1 lladdr " + mac + " REACHABLE"
	const goodPort = mac + " dev sta0 master br0"
	for _, tc := range []struct {
		name, neigh, fdb string
		wantWarm, wantOK bool
	}{
		{"cold neighbor", "", "", true, true},
		{"expired neighbor", "192.0.2.1 FAILED", "", true, true},
		{"flushed FDB", goodNeighbor, "", true, true},
		{"wrong port", goodNeighbor, mac + " dev eth0 master br0", false, false},
		{"local entry", goodNeighbor, goodPort + " permanent", false, false},
		{"ambiguous neighbor", goodNeighbor + "\n192.0.2.1 FAILED", goodPort, false, false},
		{"warm", goodNeighbor, goodPort, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			neigh, fdb, warm := tc.neigh, tc.fdb, false
			run := func(cmd string, _ ...string) ([]byte, error) {
				if cmd == "ip" {
					return []byte(neigh), nil
				}
				return []byte(fdb), nil
			}
			ok := ResolveBridgeEgress("192.0.2.1 dev br0 src 192.0.2.3", "192.0.2.3", "192.0.2.1", "br0", "sta0", run, func() {
				if warm {
					t.Fatal("repeated solicitation")
				}
				warm, neigh, fdb = true, goodNeighbor, goodPort
			})
			if ok != tc.wantOK || warm != tc.wantWarm {
				t.Fatalf("ok=%v warm=%v", ok, warm)
			}
		})
	}
}
