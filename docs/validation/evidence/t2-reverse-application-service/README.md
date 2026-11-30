# TCP application latency during relay-to-root bulk transfers

Two physical T2s on their installed 6595 MHz, 160 MHz backhaul carried eight bulk TCP streams while the root repeatedly opened a connection to the relay and exchanged a 1 KiB echo. With per-stream pacing and receive steering on both devices, receiver throughput increased from 1.35–1.38 to 2.096 Gbit/s. All 320 transactions in the two paced windows completed within 80 ms, compared with 55/320 in the two stock windows. Both paced windows exceeded the 10 ms application p95 target and recorded TCP retransmissions. [Preregistered criteria](protocol.md)

| Slot | Receiver Gbit/s | Echoes within 80 ms | Within 10 ms | Application p95 | Bulk TCP retransmissions |
|---|---:|---:|---:|---:|---:|
| A1, stock, unpaced | 1.346 | 28/160 | 3 | >80 ms | 0 |
| B1, receive steering and pacing | 2.096 | 160/160 | 50 | 17.81 ms | 844 |
| B2, receive steering and pacing | 2.096 | 160/160 | 38 | 20.22 ms | 362 |
| A2, stock, unpaced | 1.378 | 27/160 | 0 | >80 ms | 15 |

The bulk receiver ran on the root router. Each 18-second slot used four iperf3 processes with two streams each. The paced slots offered 2.10 Gbit/s in aggregate. The echo includes a fresh TCP connection, writing and reading the payload. Every scheduled attempt counts toward the percentile. In A1 one complete reply took longer than 80 ms and missed its deadline. The comparison changes both receive steering and pacing together. It cannot attribute the gain to one setting alone. Prior ICMP measurements on the pair are [published separately](../t2-root-parent-handover/sustained-directional-calibration/README.md).

The root AP reported −43 to −44 dBm in all eight station snapshots surrounding the four slots. Its TX-failed and miscellaneous RX-drop counters stayed flat in every slot. With this same signal range the application returned between 27 and 160 on-time responses per slot. The snapshot PHY rate is the last observed radio rate in that direction. Receiver payload and deadline completion measure the sustained path. The archives include both station snapshots for each slot.

All 44 independent Ethernet management checks succeeded, all eight receive queue masks returned to zero and the boot IDs, network and wireless configuration hashes matched on each endpoint. Both endpoints returned both post-test Wi-Fi pings. Run `python3 score.py` in this directory to recompute the [results](results.json) from the [first stock](a1.tgz), [first paced](b1.tgz), [second paced](b2.tgz) and [last stock](a2.tgz) captures.

A subsequent [application-aware rate search](search/README.md) found a repeated 10 ms operating point at 1.073 Gbit/s.
