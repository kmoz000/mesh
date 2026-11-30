# Forwarded unpaced TCP with TBF and fq_codel

One private relay-to-root experiment met the 10 ms loaded latency budget and fell 42.3 Mbit/s short of the 2.000 Gbit/s receiver goal. Eight unpaced streams delivered 1.958 Gbit/s with a 7.283 ms p95 and 60/60 ping replies. Both adjacent unshaped controls exceeded 2 Gbit/s and exceeded the latency budget. The predeclared repeat required both goals, so this profile has one treated observation.

| Private VLAN state | Receiver Gbit/s | Loaded p95 ms | Replies | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| A1, unshaped | 2.1960 | 13.115 | 60/60 | 110 |
| B1, TBF with fq_codel | 1.9577 | 7.283 | 60/60 | 699 |
| A2, unshaped | 2.3179 | 10.916 | 60/60 | 811 |

The namespace sender, private 802.1Q route, static HTTP token, 1,472-byte ICMP payload check, eight-second bulk windows, common monotonic receiver-byte calculation, bilateral RPS mask b, and 100 ms probe method reproduced the separate FIFO trial. Each of four iperf3 processes bound the source in the relay namespace and opened two TCP streams to a listener on the root. The two experiments had separate fixture lifecycles and contemporaneous A1/A2 controls. [FIFO method and results](../private-vlan-shaping/README.md)

The target kernel first instantiated and removed the proposed parent and child on a disposable namespace veth. During B1 only the relay's private VLAN upper cavls4090 carried the measured shaper. TBF read back 2,180 Mbit/s, realized burst 261,872 bytes and nominal latency 5 ms. The fq_codel child reported a 512-packet limit, 1,024 flows, 1,518-byte quantum on the VLAN, 2 ms target, 40 ms interval and ECN enabled. The private VLAN TX byte delta and both qdisc sent-byte deltas agreed exactly at 2,060,291,047 bytes. At the root AP the wireless peer RX counter advanced 2,065,737,177 bytes. The 8.04 s common interval produced 2.050 Gbit/s of qdisc-accounted traffic and 1.958 Gbit/s of TCP receiver payload. Configuring the 2.180 Gbit/s ceiling did not make the queue sustain that gross rate.

The parent and child each reported the same 1,360,982 packets and 25 drops. TBF recorded 40,054 overlimit events, while fq_codel recorded zero packet-limit drops and zero ECN marks. Sixteen half-second snapshots observed a maximum backlog of 1,046,174 bytes and 30 packets. Raw snapshots include both layers and should not be added together.

All 45 independent Ethernet checks returned. Both local guardians restored the original four zero masks on each radio. The private namespace, VLANs, route, test listeners and scoped firewall entries were removed, the original untagged qdiscs read noqueue, and reciprocal source-bound Wi-Fi pings passed 2/2 after cleanup. The root continued running its deployed controller and the relay its stock agent.
