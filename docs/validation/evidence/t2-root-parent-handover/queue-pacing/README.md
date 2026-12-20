# Bidirectional software queue steering and TCP pacing

On the already operating 6595 MHz/160 MHz backhaul, four iperf3 processes each ran two TCP streams for eight seconds, bound to the Wi-Fi service address. This is a separate comparison from the earlier single-process eight-stream run. Receiver goodput uses total received application bytes over the common root-clock interval from launching the four clients to their final completion. RTT p95 uses nearest rank on 60 concurrent source-bound echo requests per transfer. Every probe completed within its corresponding transfer window.

| Treatment, root → relay / relay → root | Receiver Gbit/s | Loaded p95 ms |
| --- | --- | --- |
| A1 original queue masks, unpaced | 1.448 / 1.427 | 4.620 / 4.233 |
| Bilateral mask b, unpaced | 2.410 / 2.557 | 21.234 / 23.978 |
| Bilateral mask b, 265 Mbit/s per stream | 2.112 / 2.112 | 9.258 / 10.142 |
| Bilateral mask b, 255 Mbit/s per stream | 2.033 / 2.033 | 7.279 / 6.117 |
| Repeat 255 Mbit/s per stream | 2.033 / 2.030 | 7.560 / 8.063 |
| A2 original queue masks, unpaced | 1.601 / 1.421 | 5.029 / 4.633 |

Each transfer received 60/60 probes. The 2.04 Gbit/s aggregate offer cleared both the 2 Gbit/s receiver threshold and 10 ms latency ceiling twice in each direction. The line rate in this table is a sender workload setting. The sender's iperf control state echoed the requested per-stream pacing target in forward and reverse. See the scored JSON for TCP retransmission counts, peer byte deltas and all rates before rounding.

Both devices had online CPUs 0–3, four existing wireless VIF receive queues, zero original masks and zero flow counters. Two independent local guards temporarily applied mask b (CPUs 0, 1 and 3) to the AP and STA queues, and restored all eight original masks. Channel, width and scheduler stayed at their original values. The 135 authenticated Ethernet echo checks all succeeded. Private listeners, their narrow temporary firewall rule and trial stages were removed. The normal controller and agent continued to run. The mask, rates and number of streams describe this workload on these devices.
