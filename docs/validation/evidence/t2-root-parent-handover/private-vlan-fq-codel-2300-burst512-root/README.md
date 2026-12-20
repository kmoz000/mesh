# Root-to-relay forwarded TCP at 2.30 Gbit/s with a 512 KiB burst

The 2.30 Gbit/s gross setting did not qualify as a repeatable operating point under the joint target. The predeclared requirements were at least 2.000 Gbit/s of receiver TCP payload, at most 10 ms loaded p95, and 60/60 probe replies. The first shaped window passed and triggered the predeclared repeat.

| Window | Receiver Gbit/s | Loaded p95 ms | Ping replies | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| A1 | 2.0951 | 12.482 | 60/60 | 1,052 |
| B1 | 2.0575 | 7.077 | 60/60 | 0 |
| B2 | 1.9699 | 8.007 | 60/60 | 229 |
| A2 | 2.2328 | 16.393 | 60/60 | 875 |

Each window used the same private forwarded 802.1Q route and four independent reverse iperf3 connections with two unpaced TCP streams per process, sustained for eight seconds. The receiving client in the relay namespace at 198.18.97.6 initiated each connection to the root listener at 198.18.97.1 with iperf3 -R. The root server originated TCP payload locally; the relay forwarded that payload from the tagged Wi-Fi link to the destination namespace. Every JSON receipt confirms reverse mode. The goodput denominator is the common relay-monotonic interval spanning all four processes, including startup and completion. All 60 time-stamped source-bound ICMP probes were inside that interval. Each T2 held its four wireless RX queues at the previously tested mask b. The physical data path remained on its 6595 MHz, 160 MHz association.

A1 and A2 used the private VLAN’s original noqueue. TBF and fq_codel were attached only to the root private VLAN upper cavlr4090 above br-lan. The relay VLAN upper retained noqueue throughout. The root TBF parent reported a 524,112-byte realized burst and 5 ms nominal latency for the requested 512 KiB bucket. Its fq_codel child used a 512-packet limit, 2 ms target and 40 ms interval. The namespace verification and actual VLAN readbacks are archived separately. [Prior 256 KiB reverse trial](../private-vlan-fq-codel-2300-root/README.md)

| Shaped window | TBF/child sent bytes | VLAN TX bytes | AP peer TX bytes¹ | TBF/child drops | TBF overlimits | Peak sampled queue bytes² |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| B1 | 2,175,176,280 | 2,175,176,280 | 2,179,084,008 | 0/0 | 2,394 | 545,040 |
| B2 | 2,080,224,906 | 2,080,224,906 | 2,083,775,676 | 0/0 | 372 | 0 |

¹ The AP counts the Wi-Fi peer’s ordinary traffic as well as the test. Its 32-bit byte delta is taken modulo 2³². VLAN counters and receiver counters identify the private flow independently.

² Half-second qdisc samples on the root, up to 18 per window. The parent and child account for the same queue traffic; their totals must not be added.

After A2 both local guards restored the original four zero RX masks on each device. The private VLANs, qdiscs, namespace, veth, routes, firewall exceptions, listeners and staging files were removed. Both untagged Wi-Fi directions returned 2/2 pings, and 58/58 numbered Ethernet management checks returned. The committed physical root and stock relay retained their service identities and configurations.

## Burst comparison and CPU readback

The earlier, separate 256 KiB run recorded 1.9931 Gbit/s, 7.170 ms p95, 8,064 TBF overlimit events and 1 retransmission. The 512 KiB repeat had fewer TBF overlimit events than its passing first window and delivered less receiver payload. Increasing the bucket did not produce a repeatable 2 Gbit/s operating point. The present experiment requested a 512 KiB bucket at the same 2.30 Gbit/s ceiling and held the fq_codel parameters fixed. Kernel token replenishment times were not measured directly. Queue events and receiver throughput can show a change across these sessions, but cannot establish the source of an application delay.

| Current window | Per-process root sender CPU % | Per-process relay receiver CPU % |
| --- | --- | --- |
| A1 | 1.8, 2.7, 1.8, 1.7 | 15.3, 21.7, 16.1, 15.8 |
| B1 | 2.2, 2.3, 2.3, 1.8 | 11.2, 11.3, 12.8, 8.8 |
| B2 | 1.9, 1.8, 2.4, 1.9 | 13.0, 12.4, 13.2, 11.9 |
| A2 | 1.9, 2.0, 2.4, 1.8 | 14.7, 15.2, 18.5, 14.0 |

CPU percentages come from the four existing iperf3 JSON receipts, ordered by listening port 5202–5205. They measure process utilization and omit other system work, including driver and interrupt processing.
