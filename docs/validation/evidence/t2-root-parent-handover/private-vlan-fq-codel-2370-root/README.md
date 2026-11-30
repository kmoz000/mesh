# Root-to-relay TCP to a forwarded client at a 2.37 Gbit/s ceiling

The 2.37 Gbit/s gross setting did not qualify as a repeatable operating point under the joint target. The predeclared requirements were at least 2.000 Gbit/s of receiver TCP payload, at most 10 ms loaded p95, and 60/60 probe replies. The protocol required a passing first shaped run for a repeat. The observed 1.9590 Gbit/s missed the receiver floor, so the final unshaped control followed B1 immediately.

| Window | Receiver Gbit/s | Loaded p95 ms | Ping replies | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| A1 | 2.1000 | 10.557 | 60/60 | 406 |
| B1 | 1.9590 | 8.078 | 60/60 | 1,226 |
| A2 | 2.3027 | 16.424 | 60/60 | 406 |

Each window used the same private forwarded 802.1Q route and four independent reverse iperf3 connections with two unpaced TCP streams per process, sustained for eight seconds. The receiving client in the relay namespace at 198.18.97.6 initiated each connection to the root listener at 198.18.97.1 with iperf3 -R. The root server originated TCP payload locally; the relay forwarded that payload from the tagged Wi-Fi link to the destination namespace. Every JSON receipt confirms reverse mode. The goodput denominator is the common relay-monotonic interval spanning all four processes, including startup and completion. All 60 time-stamped source-bound ICMP probes were inside that interval. Each T2 held its four wireless RX queues at the previously tested mask b. The physical data path remained on its 6595 MHz, 160 MHz association.

A1 and A2 used the private VLAN’s original noqueue. TBF and fq_codel were attached only to the root private VLAN upper cavlr4090 above br-lan. The relay VLAN upper retained noqueue throughout. The root TBF parent used a 256 KiB requested burst (261,885-byte kernel readback) and 5 ms nominal latency. Its fq_codel child used a 512-packet limit, 2 ms target and 40 ms interval. The namespace verification and actual VLAN readbacks are archived separately. [Previous 2.30 Gbit/s root-originating path](../private-vlan-fq-codel-2300-root/README.md)

| Shaped window | TBF/child sent bytes | VLAN TX bytes | AP peer TX bytes¹ | TBF/child drops | TBF overlimits | Peak sampled queue bytes² |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| B1 | 2,069,963,864 | 2,069,963,864 | 2,073,440,901 | 0/0 | 2,983 | 204,390 |

¹ The AP counts the Wi-Fi peer’s ordinary traffic as well as the test. Its 32-bit byte delta is taken modulo 2³². VLAN counters and receiver counters identify the private flow independently.

² Half-second qdisc samples on the root, up to 18 per window. The parent and child account for the same queue traffic; their totals must not be added.

After A2 both local guards restored the original four zero RX masks on each device. The private VLANs, qdiscs, namespace, veth, routes, firewall exceptions, listeners and staging files were removed. Both untagged Wi-Fi directions returned 2/2 pings, and 48/48 numbered Ethernet management checks returned. The committed physical root and stock relay retained their service identities and configurations.
