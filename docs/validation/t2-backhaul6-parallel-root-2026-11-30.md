# TCP capacity of the active 6 GHz T2 backhaul

The existing single-link 6595 MHz/160 MHz backhaul delivered **1.671 Gbit/s from root to relay and 1.481 Gbit/s from relay to root** with four independent iperf3 processes carrying two TCP streams each. The rates count payload received over the common launch-to-finish interval for all four processes. These router-to-router measurements used the already active AP and station, with their original RF settings. They do not measure an access client or a multi-hop path. [Exact per-direction rates](evidence/t2-backhaul6-parallel-root-2026-11-30/results.csv)

| Eight TCP streams, eight seconds per direction | Root → relay / relay → root, full-window Gbit/s | Loaded RTT p95, ms | Retransmits |
| --- | ---: | ---: | ---: |
| One iperf3 process with eight streams | 1.373 / 1.383 | 4.756 / 6.410 | 1 / 0 |
| Four processes with two streams each | 1.671 / 1.481 | 5.202 / 8.078 | 0 / 0 |

Endpoints bound to 10.98.98.1 and 10.98.98.2. The root bridge learned the relay station MAC on wmbh0. During four-process upload the root Wi-Fi TX counter advanced by 1,752,612,800 bytes while Ethernet TX advanced by 4,052 bytes. The reverse run added 1,557,412,489 bytes to Wi-Fi RX and 10,438 bytes to Ethernet RX. Driver counters, TCP payload and elapsed-time observations cover different protocol layers. The peer's native QSDK readback showed four chains in each direction and a last TX PHY estimate of 3.843 Gbit/s during all four runs. [Per-port deltas and native peer readings](evidence/t2-backhaul6-parallel-root-2026-11-30/radio.csv)

Root CPU 2 averaged 94.9% softirq time on four-process upload and 96.7% on download. Other cores had spare capacity. None of the 250 source-bound loaded ICMP probes timed out. The result motivates a controlled queue-placement comparison and does not prove the cause of the throughput ceiling. The root retained its original radio and route, and the temporary benchmark directory was removed. [Raw throughput, CPU, RF and latency data](evidence/t2-backhaul6-parallel-root-2026-11-30/bench.tgz) · [Root cleanup and path verification](evidence/t2-backhaul6-parallel-root-2026-11-30/cleanup)
