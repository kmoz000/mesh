# T2 isolated wired → radio → wired path trial, 29 November 2026 UTC

The root (`10.255.255.38`) and relay (`10.255.255.39`) each retained their
main routing table, default route, `eth0` carrier, radio configuration and
daemon during this trial. A token-scoped guard added a temporary loopback
`/32` on each router (`198.18.254.1` root, `.2` relay), one source/destination
policy rule at priority 12026, and one destination route in table 2026. Two
router-local 120-second cleanup timers were armed before the policy changes.
No link was taken down and no firewall rule was added.

The test changed only the table-2026 route on **both** routers. The wired
phase selected the peer's `192.168.24.x` address over `eth0`; the radio phase
selected the existing `10.98.98.x` peer over root `br-lan` and relay
`wmbhsta0`. `ip route get <peer-test-IP> from <local-test-IP>` read back the
selected interface and gateway in every phase. Five source-bound TCP connect
attempts per direction and phase reached the existing iperf3 listener on port
5201. The connect timer measures TCP setup time; it is not an ICMP RTT or
an application throughput measurement.

| Phase | Root → relay TCP connects | Median / max setup | Relay → root TCP connects | Median / max setup |
| --- | ---: | ---: | ---: | ---: |
| Wired `eth0` | 5/5 | 1.756 / 1.800 ms | 5/5 | 1.555 / 1.588 ms |
| Radio | 5/5 | 3.622 / 6.729 ms | 5/5 | 2.789 / 2.887 ms |
| Wired `eth0` restored | 5/5 | 1.629 / 1.950 ms | 5/5 | 1.579 / 1.614 ms |

The corrected [v2 machine evidence](evidence/t2-policy-wired-radio-v2-2026-11-29.json)
records the three route readbacks, all 30 connection times, and the complete
before/after boot, rule, main-route, address and `eth0` carrier snapshots.
There were 0/30 failed TCP connections and no before/after snapshot drift.
The host cleanup removed both token directories; a final readback found no
test address, priority-12026 rule, table-2026 route or guard state on either
router. Both boot IDs were unchanged.

An [initial attempt](evidence/t2-policy-wired-radio-2026-11-29.json) sent
source-bound TCP to port 22. The firewall permits peer SSH only for the
existing `192.168.24.x` source/destination pair, so all 30 synthetic-address
connections failed despite correct policy route selection. That script
mistakenly marked zero successes as a pass. Its evidence now records the
original reported value and the corrected failed result; the revised tool
requires every connection attempt to succeed.

This experiment proves an **injected, isolated test-flow path selection**
with live traffic. It does not prove cable-loss detection, Ethernet carrier
failover, client traffic recovery, or autonomous production failover. The
current `routefailover.Manager` can move a single backhaul address/default
route between an MLO interface and one single-link station in the main table;
it has no wired target or source-policy table. Running it against these live
base routes would not have isolated the experiment. A production wired
failover implementation needs a scoped route owner and measured loss/recovery
trigger before this test can become an automatic-failover acceptance case.
