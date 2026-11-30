# Sustained directional TCP calibration on the T2 backhaul

On 30 November 2026 the two T2 routers carried repeated, separately timed 30-second TCP transfers over their existing 6595 MHz, 160 MHz association. The service target for this campaign was 2.000 Gbit/s of receiver payload, loaded p95 RTT at or below 10 ms and every scheduled ICMP probe returned. Each offer required two passing transfers in that direction. [Machine-readable results](results.json)

| Run | TCP sender | Offered Gbit/s | Receiver Gbit/s | Loaded p95 ms | Replies | TCP retransmits | Sender TX / peer RX PHY agreement |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| root1 | root | 2.080 | 2.0766 | 7.552 | 140/140 | 0 | 14/14 |
| relay1 | relay | 2.100 | 2.0979 | 8.838 | 140/140 | 0 | 11/14 |
| root2 | root | 2.080 | 2.0780 | 7.896 | 140/140 | 0 | 14/14 |
| relay2 | relay | 2.100 | 2.0979 | 6.621 | 140/140 | 0 | 13/14 |
| root3 | root | 2.120 | 2.1158 | 8.828 | 140/140 | 0 | 14/14 |
| relay3 | relay | 2.120 | 2.1179 | 7.422 | 140/140 | 1,903 | 14/14 |
| root4 | root | 2.120 | 2.1180 | 10.138 | 140/140 | 0 | 14/14 |
| relay4 | relay | 2.120 | 2.0487 | 10.552 | 139/140 | 2,006 | 13/14 |

The fastest offers that passed twice were 2.08 Gbit/s from the root and 2.10 Gbit/s from the relay, delivering at least 2.0766 and 2.0979 Gbit/s respectively. Raising the offer to 2.12 Gbit/s missed a budget on each repeat. From the root, loaded p95 rose to 10.138 ms. From the relay, the receiver obtained 2.0487 Gbit/s at 10.552 ms, with one unanswered probe and 2,006 TCP retransmissions. The search had no fresh stock control for a production configuration change.

## How the rates were chosen

The initial offers came from earlier eight-second trials on this pair. The root then ran the candidate ARM64 binary with `cameshd radio calibrate -` before each subsequent transfer, using only completed 30-second observations. A host harness applied the proposed offer to temporary iperf3 senders. The search bounds were 2.00–2.12 Gbit/s aggregate with 5 Mbit/s resolution and a four-transfer budget per direction, including the two initial runs. [Earlier trials](../directional-pacing/README.md) · [Input for the first decision](adaptive/root3.input.json) · [First proposal](adaptive/root3.decision.json) · [Final input](adaptive/final.input.json) · [Final decision](adaptive/final.decision.json)

Each transfer used four iperf3 processes connected to separate listeners, with two parallel TCP data streams per process. The root initiated all tests. Reverse mode placed the payload sender on the relay. Receiver goodput sums payload bytes from the four iperf3 results over the common wall interval on the root’s boot clock. Each sender was paced per stream. Four receive queues per wireless VIF used the same temporary CPU mask as the earlier hardware comparison. A source- and interface-bound probe on the root sent ICMP every 200 ms for 28 seconds, starting about one second after launch. The analysis checked sequence continuity, timing validity and that all 140 sends and their full reply deadlines were within the shared transfer interval, allowing for the boot-time anchor uncertainty. RTT is round-trip from the root for both traffic directions. Source code and binary build revision for the calibrator were f583c4d. Its SHA-256 was `9d40f8894b0fca5242615e48c96d9966425f476cb91da1b994e637236bdb37e7`.

A retrospective replay also set the maximum TCP retransmissions per GiB to zero. This shows which of the same windows can support the more restrictive operational budget. [Zero-retransmission input](adaptive/zero-retrans.input.json) · [On-router decision](adaptive/zero-retrans.decision.json)

## What the radio reported

During the first four instrumented transfers, signal readings ranged from −45 to −42 dBm. The root’s TX and the relay’s RX agreed on 4.2112 Gbit/s in all 28 paired reads with the root sending. With the relay sending, 24 of 28 pairs agreed and its reported TX rate varied between 2.4675 and 6.376 Gbit/s. These reads came from two independent drivers and carry no common packet identifier. The measured TCP throughput comes from the receiving application. [Paired seed readbacks](seed/paired.jsonl.gz) · [Paired adaptive readbacks](adaptive/paired.jsonl.gz)

## Controls and scope

Four initial transfers completed before the instrumented campaign. Their receiver results were 2.0766 and 2.0780 Gbit/s from the root, and 2.0978 and 2.0979 Gbit/s from the relay, with 999, 1, 0 and 490 TCP retransmissions respectively. BusyBox rejected the requested fractional ping interval, so these four have no latency evidence and did not enter the calibration decisions. The instrumented campaign used the project’s binary ICMP probe for every subsequent window. [Initial raw transfer](tcp-only/root1.tgz) · [Instrumented raw transfer](seed/root1.tgz) · [Adaptive raw transfer](adaptive/root3.tgz)

The root guard and relay guard restored all eight original receive masks. Temporary listeners, scoped firewall access and trial files were removed. The Ethernet witness in the initial and seed sessions returned the relay boot ID and carrier over SSH, followed by a missing hostname utility. The adaptive session used uname for identification. [Seed mask readback](seed/restored-masks.txt) · [Adaptive mask readback](adaptive/restored-masks.txt) · [Adaptive management receipts](adaptive/management.json.gz)

The results apply to sender-paced router-to-router traffic, one direction at a time. The experiment did not establish the physical capacity ceiling, simultaneous duplex performance, or throughput for a separate wireless client. The [forwarded, unpaced client experiment](../private-vlan-fq-codel-2300-burst512-root/README.md) followed a different path.
