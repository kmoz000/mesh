# Directional TCP pacing on the two-stream T2 client

Upload at the highest initially qualifying offer (1.8202 Gbit/s) delivered 1.811 and 1.814 Gbit/s on the two runs, with loaded p95 of 9.817 and 13.303 ms. Download at the highest initially qualifying offer (1.4992 Gbit/s) delivered 1.492 and 1.492 Gbit/s on the two runs, with loaded p95 of 8.196 and 7.864 ms.

The 10 ms latency target reproduced for the download offer. Upload at 80% met it once and was not repeated. All offers in this sweep were below 2 Gbit/s.

| Window | Direction | Offered Gbit/s | Received Gbit/s | Loaded RTT p95 ms | ICMP replies/sent | TCP retransmits |
|---|---|---:|---:|---:|---:|---:|
| 80% | up | 1.5328 | 1.5254 | 9.273 | 81/81 | 0 |
| 80% | down | 1.4992 | 1.4920 | 8.196 | 81/81 | 0 |
| 90% | up | 1.7244 | 1.7162 | 10.029 | 81/81 | 0 |
| 90% | down | 1.6866 | 1.6766 | 10.389 | 81/81 | 0 |
| 95% | up | 1.8202 | 1.8113 | 9.817 | 81/81 | 0 |
| 95% | down | 1.7803 | 1.7689 | 10.141 | 81/81 | 0 |
| 95% replication | up | 1.8202 | 1.8135 | 13.303 | 81/81 | 0 |
| 80% replication | down | 1.4992 | 1.4920 | 7.864 | 81/81 | 0 |

The previous unpaced measurements on this constrained four-chain T2 were 1.916 Gbit/s upload and 1.874 Gbit/s download. This sweep used percentages of each directional reference. Each eight-second test ran four iperf3 processes with two TCP streams per process and standard 1500-byte MTU. The AP sent the download payload. Both endpoints recorded the target bitrate per stream. Receiver payload bytes are summed across eight streams and divided by a single client-monotonic interval that brackets all four processes, measured to 10 ms resolution.

A source-bound ICMP probe ran every 100 ms. Loaded p95 is the nearest-rank RTT from replies to attempts scheduled inside the common transfer interval. The eight windows recorded 648/648 replies and 0 sender TCP retransmissions. Differences between short windows reflect sampling and link variation.

The same SAE/PMF-protected unbridged client remained on 6595 MHz, 160 MHz width, throughout all eight windows. Both admission fields showed two spatial streams. Each sender/receiver firmware histogram contained two-stream observations and zero observations above two streams. The 5000 Mbit/s native radio scheduler setting stayed fixed, and the four software RX queues at each endpoint read back mask b before and after each window. The result describes a two-stream configuration of this four-chain client.

After the test both devices verified their original mesh association and reciprocal source-bound pings. The client returned to four streams and automatic EHT maps. Both endpoints verified their original zero RX masks and removed the temporary endpoints, rules, guards and measurement files.

The [frozen protocol](protocol.md) defines the selection rule. Run `python3 score.py` here to reproduce the [results](result.json) from the [raw receiver, RTT, admission and cleanup receipts](matched.tar.gz).
