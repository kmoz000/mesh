# Router-side shaping of forwarded Wi-Fi traffic

The relay forwarded an unpaced TCP sender in its own network namespace to a listener on the root T2. A 2.100 Gbit/s token bucket on the relay’s private VLAN carried 2,088,205,125 bytes in the measured window. Receiver goodput was 1.9845 Gbit/s with 11.218 ms loaded p95. Both values missed the predeclared joint goal of at least 2.000 Gbit/s and at most 10 ms. Every loaded ICMP request received a reply.

| State | TCP payload Gbit/s | Loaded RTT p95 ms | Replies | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| A1, unshaped | 2.3570 | 13.064 | 60/60 | 123 |
| B1, VLAN TBF | 1.9845 | 11.218 | 60/60 | 1,529 |
| A2, unshaped | 2.3402 | 12.603 | 60/60 | 187 |

Each window ran four independent iperf3 clients with two unpaced TCP streams each and a nominal duration of eight seconds. The client bound 198.18.97.6 to the namespace veth. The relay forwarded this private source through cavls4090, an 802.1Q upper on its unbridged wmbhsta0. The root listeners bound 198.18.97.1 on cavlr4090 above br-lan. A private return /32 selected the reciprocal VLAN. Both uppers used VID 4090 and MTU 1500. An HTTP token and three 1,472-byte ICMP payloads crossed this route before any performance test. During preliminary setup the target wget rejected a GNU option, then uhttpd returned 403 for a private-mode static token. Each setup restored before the corrected run.

Both T2s held the previously qualified four-queue RPS mask b throughout all three windows. Wireless settings and physical-interface qdiscs remained at their prior values. B1 used TBF handle 97: only on cavls4090, with a requested 512 KiB burst and 5 ms latency. The scheduler reported 49 drops and 66,018 overlimit events during B1. Ethernet/IP/TCP headers, queued packets and retransmissions affect the relationship between qdisc accounting and received TCP payload. The unshaped controls bracket a single shaped observation. The protocol repeated the shaped point only if it met the joint threshold, so there was no B2.

Receiver goodput uses the sum of the four receiver byte counts divided by the full common relay monotonic interval, including process startup and completion. Each interval contains 60 source-bound, one-shot ping probes launched about 100 ms apart. The p95 is the nearest rank of those replies. Raw 32-bit station-counter deltas, independent VLAN counters and receiver JSON are included. The wireless peer also carries ordinary management traffic. This is a measurement of forwarded traffic over a private tagged VLAN in the relay-to-root direction.

Both local watchdogs restored the original four zero masks. The root and relay removed the VLANs, namespace, veth, routes, listeners, scoped firewall rules, and their temporary guard stages. The original untagged path passed two source-bound pings in each direction after cleanup, and all 45 numbered Ethernet management checks returned. The deployed root controller and the stock relay continued to run.
