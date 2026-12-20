# Simultaneous TCP throughput on the 160 MHz T2 backhaul

**The T2 pair sustained at least 1.0227 Gbit/s of TCP payload in each direction at the same time in two repeats, with loaded p95 RTT of 6.616 and 6.843 ms.** All 320 probes returned, and both TCP senders reported zero retransmissions. Across the two stock controls the slower direction delivered 0.227 and 0.267 Gbit/s. The repeated minimum with receive steering and sender pacing was 3.83 times the faster stock control on that metric. The treatments changed together. A fresh session subsequently sustained 1.13549 Gbit/s per direction in two repeats. [Independent refinement](refinement/README.md)

On 30 November 2026 the root and relay both sent and received TCP payload over their existing 6595 MHz association. Four separate iperf3 processes carried four data streams in each direction for 18 seconds per run. All throughput values count receiver payload over the wall interval from first launch through last completion. [Preregistered protocol](protocol.md) · [Measurement command](window.sh) · [All inputs](final.input.json) · [Final on-device decision](final.decision.json)

| Run | Offer per direction (Gbit/s) | Root → relay (Gbit/s) | Relay → root (Gbit/s) | Loaded p95 RTT (ms) | Probe replies | TCP retransmits, root / relay |
|---|---:|---:|---:|---:|---:|---:|
| [stock1](stock1.tgz) | Unpaced | 0.2268 | 1.1264 | 5.832 | 160/160 | 0 / 0 |
| [tuned1](tuned1.tgz) | 0.8 | 0.7984 | 0.7983 | 5.315 | 160/160 | 0 / 0 |
| [tuned2](tuned2.tgz) | 0.8 | 0.7988 | 0.7987 | 5.785 | 160/160 | 0 / 0 |
| [tuned3](tuned3.tgz) | 1.25 | 1.1362 | 1.2282 | 11.069 | 160/160 | 0 / 0 |
| [tuned4](tuned4.tgz) | 1.025 | 1.0233 | 1.0233 | 6.616 | 160/160 | 0 / 0 |
| [tuned5](tuned5.tgz) | 1.025 | 1.0227 | 1.0228 | 6.843 | 160/160 | 0 / 0 |
| [tuned6](tuned6.tgz) | 1.1375 | 1.1356 | 1.1355 | 12.751 | 160/160 | 0 / 0 |
| [stock2](stock2.tgz) | Unpaced | 0.2669 | 1.1130 | 6.042 | 160/160 | 1 / 0 |

The first stock transfer returned 0.354 Gbit/s from root to relay and 1.027 Gbit/s from relay to root. The wrong temporary probe executable produced no RTT samples. It remains in the archive as an incomplete control. The subsequent campaign used the source-bound ICMP probe from `tools/t2-probe` and repeated the stock control. [Initial TCP receipts](control-without-rtt.tgz)

The stock controls bracket the treatment. During the treatment both radios distributed receive processing across three CPUs. Each sender used the same requested offer per direction. The candidate binary chose each offer after processing the preceding windows. The search scores the slower direction, requires two passing repeats and accounts for the round-trip probes within the simultaneous load. The tests ran between the two router network stacks. Eight-stream one-way tests and forwarded-client measurements follow different traffic patterns. [One-way results](../t2-root-parent-handover/sustained-directional-calibration/README.md) · [Dedicated client measurements](../t2-client6-parked-station-2026-11-30/paced/README.md)

The root radio reported a TX PHY rate of 4.2112 Gbit/s throughout the first stock window. Signal was −45 dBm at the root and −42 dBm at the relay. Root CPU 2 was fully busy over the interior sample span of both stock controls. At the twice-qualified 1.025 Gbit/s offer, CPU 2 was 54% and 55% busy on the root. At 1.1375 Gbit/s per sender both receivers exceeded 1.135 Gbit/s, but p95 reached 12.751 ms. The search ended at its run budget with a gap between the highest repeated pass and the next higher miss.

The capture contains 65 time-matched pairs of driver station observations. Driver counters and rates were sampled independently of receiver payload. All 84 Ethernet management checks returned the original relay identity and live carrier. The routers retained their boot IDs and wireless/network configuration hashes, both restored their original four CPU masks, and each returned both final source-bound Wi-Fi pings. The temporary listeners and scoped firewall rule were removed. [Paired radio statistics](radio-samples.json) · [Raw driver samples](paired-active.jsonl.gz) · [Management](management.json.gz) · [Restored masks](restore) · [Root](root-after.gz) · [Relay](relay-after.gz)

The candidate ARM64 executable was built from commit `0b0e20702b5439d6b1ce5d3afe193f50df98d2e6`. SHA-256 `46346e8afd11b630a323d65732c879df85d6cab069331b42977a8c5417da555a`. Reproduce the decision with `cameshd radio calibrate final.input.json`.
