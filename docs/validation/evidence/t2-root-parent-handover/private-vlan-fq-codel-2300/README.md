# Forwarded TCP at a 2.30 Gbit/s shaper ceiling

Both shaped windows met the joint target on this relay-to-root path. The predeclared requirements were at least 2.000 Gbit/s of receiver TCP payload, at most 10 ms loaded p95, and 60/60 probe replies. A passing first shaped run triggered one independent repeat before the final unshaped control.

| Window | Receiver Gbit/s | Loaded p95 ms | Ping replies | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| A1 | 2.4598 | 13.199 | 60/60 | 230 |
| B1 | 2.1236 | 8.918 | 60/60 | 1,019 |
| B2 | 2.1233 | 9.749 | 60/60 | 1,106 |
| A2 | 2.4123 | 14.514 | 60/60 | 448 |

Each window used the same private forwarded 802.1Q route and four unpaced sender processes with two TCP streams per process, sustained for eight seconds. The end-to-end TCP source in a relay network namespace was 198.18.97.6 and the root listener was 198.18.97.1. The goodput denominator is the common relay-monotonic interval spanning all four processes, including startup and completion. All 60 time-stamped source-bound ICMP probes were inside that interval. Each T2 held its four wireless RX queues at the previously tested mask b. The physical data path remained on its 6595 MHz, 160 MHz association.

A1 and A2 used the private VLAN’s original noqueue. Only the gross ceiling changed from the previous 2.18 Gbit/s experiment. The shaper was attached to the relay VLAN upper cavls4090. Its TBF parent used a 256 KiB requested burst and 5 ms nominal latency. Its fq_codel child used a 512-packet limit, 2 ms target and 40 ms interval. The namespace verification and actual VLAN readbacks are archived separately. [Earlier physical result](../private-vlan-fq-codel/README.md)

| Shaped window | TBF/child sent bytes | VLAN TX bytes | AP peer RX bytes¹ | TBF/child drops | TBF overlimits | Peak sampled queue bytes² |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| B1 | 2,235,247,506 | 2,235,247,506 | 2,241,152,882 | 47/47 | 51,140 | 1,140,042 |
| B2 | 2,236,555,437 | 2,236,555,437 | 2,242,467,293 | 47/47 | 52,613 | 1,000,754 |

¹ The AP counts the Wi-Fi peer’s ordinary traffic as well as the test. Its 32-bit byte delta is taken modulo 2³². VLAN counters and receiver counters identify the private flow independently.

² Sixteen half-second qdisc samples per window. The parent and child account for the same queue traffic; their totals must not be added.

After A2 both local guards restored the original four zero RX masks on each device. The private VLANs, qdiscs, namespace, veth, routes, firewall exceptions, listeners and staging files were removed. Both untagged Wi-Fi directions returned 2/2 pings, and 55/55 numbered Ethernet management checks returned. The committed physical root and stock relay retained their service identities and configurations.

The root T2 ran `cameshd radio calibrate` on the matched measurements in both directions. It selected the relay egress queue under the joint throughput, latency and probe-loss policy. Adding a limit of 100 sender TCP retransmissions per GiB of received payload disqualified that queue. Neither policy qualified the reciprocal root egress queue. This was a read-only replay from a temporary ARM64 executable. The installed controller PID and start time, AP ifindex and configuration hashes matched after cleanup. [On-device decisions and build identity](device-calibration.json)
