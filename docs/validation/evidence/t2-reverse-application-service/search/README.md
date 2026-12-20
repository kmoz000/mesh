# A repeatable operating point for 10 ms application latency

With eight bulk TCP streams traveling from relay to root, the highest tested offer that passed twice was 1.0752 Gbit/s. Receiver payload was 1.073 Gbit/s on both runs. All 320 fresh TCP connections completed their 1 KiB echo by the 80 ms deadline. The 95th-percentile transaction times were 9.58 and 9.28 ms. Bulk senders recorded zero TCP retransmissions. The results apply to this direction, pair and workload on the installed 160 MHz link. [Search protocol](protocol.md)

| Offer Gbit/s | Receiver Gbit/s | Echoes within 80 ms | Application p95 ms | Bulk TCP retransmissions |
|---:|---:|---:|---:|---:|
| 1.6800 | 1.676 | 160/160 | 12.14 | 0 |
| 1.3440 | 1.342 | 160/160 | 10.80 | 0 |
| 1.0752 | 1.073 | 160/160 | 9.58 | 0 |
| 1.0752 repeat | 1.073 | 160/160 | 9.28 | 0 |

The steps were 20% apart. Rates between the last two tested offers remain unresolved. All 44 independent Ethernet management checks succeeded. Both routers retained their original boot, channel, network and wireless configuration hashes, restored all eight receive queue masks to zero and passed their post-test Wi-Fi probes. The comparison at [2.10 Gbit/s offered](../README.md) used the same application and path. It exceeded 10 ms on both repeats.

Run `PYTHONDONTWRITEBYTECODE=1 python3 replay.py` here to reproduce the [complete search](results.json) from the four archived iperf3 and application captures.

The candidate Linux ARM64 `cameshd radio calibrate` command reproduced the application-qualified point across all eight stock, paced and descending windows. [Command inputs and outputs](../../t2-application-calibration-replay/README.md)
