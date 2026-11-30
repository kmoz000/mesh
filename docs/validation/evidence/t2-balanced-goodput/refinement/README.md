# Independent refinement of the simultaneous T2 throughput range

**Both 18-second repeats delivered at least 1.13549 Gbit/s each way simultaneously, or 2.271 Gbit/s combined.** Loaded p95 RTT was 6.050 and 6.717 ms. All 320 probes returned and neither sender retransmitted a TCP segment. The slower direction delivered 0.088 and 0.238 Gbit/s in the stock controls. The best repeated slower-leg goodput was 4.77 times the faster of those stock controls.

The search stopped at its prespecified upper offer of 1.1375 Gbit/s in each direction. The identical offer in the preceding session had 12.751 ms p95, above the 10 ms budget. A fixed rate would have missed that change on this same physical pair. The measurements establish throughput for these time windows and leave the absolute ceiling open.

The two T2 routers sent and received TCP data simultaneously at 6595 MHz/160 MHz. Both stock controls and all treatment windows used the same workload as the first campaign. The candidate made each new measurement decision using only this session. Each run lasted 18 seconds, with four TCP streams in each direction and 160 scheduled RTT probes inside the overlap. [Prespecified protocol](protocol.md) · [Original campaign and collection method](../README.md) · [Input](final.input.json) · [On-device decision](final.decision.json)

| Run | Offer per direction (Gbit/s) | Root → relay (Gbit/s) | Relay → root (Gbit/s) | Loaded p95 RTT (ms) | Probe replies | TCP retransmits root / relay |
|---|---:|---:|---:|---:|---:|---:|
| [stock1](stock1.tgz) | Unpaced | 0.0877 | 1.2016 | 4.357 | 160/160 | 0 / 0 |
| [tuned1](tuned1.tgz) | 1.08125 | 1.0794 | 1.0794 | 5.503 | 160/160 | 0 / 0 |
| [tuned2](tuned2.tgz) | 1.08125 | 1.0793 | 1.0794 | 5.998 | 160/160 | 0 / 0 |
| [tuned3](tuned3.tgz) | 1.1375 | 1.1357 | 1.1357 | 6.050 | 160/160 | 0 / 0 |
| [tuned4](tuned4.tgz) | 1.1375 | 1.1356 | 1.1355 | 6.717 | 160/160 | 0 / 0 |
| [stock2](stock2.tgz) | Unpaced | 0.2381 | 1.1016 | 5.161 | 160/160 | 0 / 0 |

All 63 Ethernet management samples returned the original relay identity and carrier. Both routers restored their four original receive-queue masks, retained their original boot and network configuration hashes, and each returned both post-trial Wi-Fi probes. [Radio/CPU samples](radio-samples.json) · [Mask readbacks](restore) · [Root readback](root-after.gz) · [Relay readback](relay-after.gz)

The ARM64 candidate used source a291dece1eeb3c9e78ac80cc4785f6a6ebfdde91 and SHA-256 `b550ad4152bb07cd49892f66095261ada7ca92a6ad2fe6a5cd4865b8ad961b15`. The calibration algorithm and ICMP collector matched the first campaign.
