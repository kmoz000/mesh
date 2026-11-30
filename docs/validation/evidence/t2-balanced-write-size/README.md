# Simultaneous TCP throughput and latency on the T2 backhaul

The production 6 GHz, 160 MHz association carried 1.197 Gbit/s of TCP receiver payload **in each direction at the same time** in two 18-second runs with 128 KiB application writes. Loaded round-trip p95 was 9.07 and 8.76 ms. Both senders recorded zero retransmissions and all 320 scheduled probes returned. The lower of the two combined rates was 2.394 Gbit/s. The previous repeated slower-direction result on this pair was 1.13549 Gbit/s. These measurements describe the two router endpoints with temporary receive steering and paced TCP senders. [Prespecified comparison](protocol.md) · [Earlier measurements](../t2-balanced-goodput/refinement/README.md)

| Slot | Write length | Root → relay Gbit/s | Relay → root Gbit/s | Loaded p95 ms | Probes | TCP retransmits, root / relay |
|---|---:|---:|---:|---:|---:|---:|
| [A1](a1.tgz) | 128 KiB | 1.1970 | 1.1972 | 9.070 | 160/160 | 0 / 0 |
| [B1](b1.tgz) | 32 KiB | 1.1398 | 1.1671 | 14.145 | 160/160 | 0 / 169 |
| [B2](b2.tgz) | 32 KiB | 1.1979 | 1.1978 | 10.376 | 160/160 | 0 / 0 |
| [A2](a2.tgz) | 128 KiB | 1.1980 | 1.1981 | 8.757 | 160/160 | 0 / 0 |

Each direction had four streams offered a total of 1.20 Gbit/s. The root initiated all four iperf3 processes, two in reverse mode. Receiver goodput uses the full wall interval that brackets all processes. A source-bound ICMP observer sent 160 scheduled probes at 100 ms inside the transfer overlap. The 32 KiB setting missed the 10 ms latency budget in both slots. A1 and A2 establish a roughly 5.4% higher repeated simultaneous operating point than the previous campaign. The smaller-write comparison and the historical rate comparison answer different questions. [Per-window receiver measurements](results.json) · [Transfer command](window.sh) · [Replay](score.py)

The radio reported four spatial streams in at least 96.7% of observations in each direction in B1, B2 and A2. Both peers' counters showed predominantly MCS 9 root to relay and MCS 10 relay to root. These are independent per-peer firmware histogram deltas with no MCS-to-stream pairing. A1's pre-transfer query returned no histogram, so the A1 delta is unavailable. Root CPU time spent in softirq on its busiest softirq core was 57.9%, 91.5%, 69.6% and 51.6% in slot order. Native TX retry ratios fell on both peers in the smaller-write slots. All four interior sample intervals recorded zero native TX failures. Core time includes other kernel work. The comparison establishes the workload effect on this pair and leaves the causes of individual packets' delays unresolved. [CPU and retry counters](cpu-peer.json) · [Source-aligned station samples](paired-active.jsonl.gz)

All 44 independent Ethernet management samples returned the original relay identity and carrier. The local guards restored all eight receive-queue CPU masks. Both routers retained their boot IDs, network and wireless configuration hashes, original associations and bidirectional reachability. The temporary listeners and scoped firewall rule were removed. [Management checks](management.json.gz) · [Queue mask receipts](restore) · [Root after](root-after.gz) · [Relay after](relay-after.gz)

Reproduce the receiver and firmware summary with `python3 score.py` and the CPU summary with `python3 cpu-peer.py a1 b1 b2 a2` from this directory.
