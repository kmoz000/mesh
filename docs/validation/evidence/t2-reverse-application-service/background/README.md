# DSCP marking of bulk traffic at 2.10 Gbit/s offered

Four matched 18-second windows used receive steering, the same sender pacing, a single 160 MHz T2 backhaul and 160 unmarked application transactions per window. At the AP, packet captures verified bulk DSCP 0 on the controls and 8 (CS1) on both treatments. Every captured echo reply retained DSCP 0. All 640 transactions completed by 80 ms. Application p95 was higher in both marked windows. Every window delivered over 2 Gbit/s. None passed the joint 10 ms application target. The receive captures establish the IP traffic classes; the radio's internal queue selection was unmeasured. [Protocol](protocol.md)

| Bulk marking | Receiver Gbit/s | 1 KiB transaction p95 ms | Bulk retransmissions |
|---|---:|---:|---:|
| Default A1 | 2.094 | 18.54 | 1,070 |
| CS1 B1 | 2.097 | 24.75 | 4 |
| CS1 B2 | 2.096 | 23.26 | 225 |
| Default A2 | 2.095 | 19.46 | 0 |

All 46 Ethernet management checks succeeded. Both boots and configuration hashes matched, all eight receive queue masks were restored to zero and both endpoints passed their post-test Wi-Fi probes. Run `python3 replay.py` here to reproduce the [measurements and header checks](results.json). The separate [application rate search](../search/README.md) qualified 1.073 Gbit/s under the stricter latency budget.
