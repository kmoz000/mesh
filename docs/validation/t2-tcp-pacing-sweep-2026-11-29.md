# T2 bidirectional TCP pacing sweep, 29 November 2026

This was a bounded traffic-only diagnostic on the installed `22c49f1` candidate. It tests whether pacing the test generator reduces the reverse-direction collapse observed under unpaced, bidirectional TCP. It is not a mesh policy and does not establish production throughput or roaming performance.

## Guard and method

Root `10.255.255.38` and relay `10.255.255.39` were reachable over management SSH before and after. Their boot IDs were respectively `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`; `/usr/sbin/wmeshd` SHA-256 on both was `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`. The root AP `wmbh0` reported relay `00:03:7f:12:1b:1b` as `[AUTHORIZED]`; the relay reported `wpa_state=COMPLETED`, BSSID `02:03:7f:12:dd:df`, 6595 MHz. Source routes used `br-lan` and `wmbhsta0`. Source-bound ping succeeded in both directions before testing and again 3/3 after. The post snapshots preserve boot, hash, management address, association, route, process, and ping evidence.

The existing root `iperf3` TCP server served five relay-originated 15-second `--bidir -P 4` runs, using `-B 10.98.98.2 -c 10.98.98.1 -p 5201 -J`. Runs used `-b 0`, `100M`, `150M`, `200M`, then `0`, in that order, from 04:57:43 through 04:58:58 UTC. There was a source-bound path and association check between runs; all five clients exited zero with empty stderr. Local `iperf3 --help` describes `-b` as a target bitrate in bits/sec, with TCP unlimited by default. The saved stream sender fields establish that the limit applied to **each** stream in this build: roughly 100, 150, or 200 Mbit/s per stream in **both** directions. The root and relay each ran independent 100 ms ICMP probes from 04:57:31 through 04:59:31, spanning all five runs. No device configuration, service, radio, TDMA, or firewall setting was changed. A transient attempt to start an additional one-off iperf3 server on the occupied port exited immediately; the pre-existing server PID 9641 served the trials and remained running.

## Results

Receiver goodput is computed by summing the four `end.streams[].receiver.bits_per_second` fields for each direction, grouped by the matching sender's `sender` flag. TCP retransmits sum the eight sender fields. CPU fields are iperf3 utilization percentages of one CPU core, not whole-system usage. ICMP p99 values are round-trip latency for samples inside each 15-second run, not per-hop one-way latency.

| Run | Relay → root receiver | Root → relay receiver | TCP retransmits | Relay/root iperf3 CPU | Root/relay ICMP p99 |
| --- | ---: | ---: | ---: | ---: | ---: |
| Unpaced before | 1,088.9 Mbit/s | 412.1 Mbit/s | 1 | 18.7% / 51.8% | 7.67 / 7.70 ms |
| 100 Mbit/s per stream | 400.1 Mbit/s | 400.0 Mbit/s | 1 | 22.3% / 29.2% | 5.48 / 5.83 ms |
| 150 Mbit/s per stream | 600.0 Mbit/s | 600.0 Mbit/s | 0 | 32.0% / 49.4% | 5.31 / 5.66 ms |
| 200 Mbit/s per stream | 799.8 Mbit/s | 799.8 Mbit/s | 0 | 40.8% / 55.8% | 6.07 / 6.47 ms |
| Unpaced after | 1,246.6 Mbit/s | 318.4 Mbit/s | 0 | 14.9% / 56.0% | 8.60 / 9.54 ms |

Both probes returned 1,200/1,200 replies, with valid timing, zero scheduler misses, and zero late replies. The bracketing unpaced results remained asymmetric while the paced runs were balanced at their requested rates. In this short test, 200 Mbit/s per stream raised the weaker direction from 318–412 to 800 Mbit/s, while aggregate bidirectional goodput was about 1.60 Gbit/s. The result supports a contention or scheduling interaction under these specific simultaneous TCP loads; it does not identify its mechanism. A capped iperf3 sender is not a deployable way to control arbitrary mesh clients. Longer, varied-load tests and implementation evidence would be required before any production capacity or latency claim.

Raw JSON, empty stderr, probe samples, and post-state snapshots are in [`raw/tcp-pace-20261129`](../../raw/tcp-pace-20261129/). The exact summarizer is [`tools/analysis/tcp-pace-summary.py`](../../tools/analysis/tcp-pace-summary.py). SHA-256 values are in the adjacent manifest.
