# T2 candidate loaded comparison, 29 November 2026 UTC

The exact CI candidate from source commit `22c49f11fb4a29cbc32603713bb109efc38ca665` was running on both Cyber Antennas T2 routers. Installed and running executable SHA-256 on both was `921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`. The root boot ID was `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`; relay boot ID was `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. The candidate rollout had been committed and both timer and boot rollback hooks were absent. The ten deauthentication trials had finished and their separate capture guard reported completion before this load began. No service, radio or firewall setting was changed for this test.

The root AP `wmbh0` and relay STA `wmbhsta0` stayed associated on `wmesh-bh`, channel 129, 6595 MHz, **160 MHz** width, center 6665 MHz. The root reported relay `00:03:7f:12:1b:1b` as `AUTHORIZED`; the relay reported AP BSSID `02:03:7f:12:dd:df`. Routes selected root `10.98.98.1` via `br-lan` and relay `10.98.98.2` via `wmbhsta0`. Both routers ran `iperf3` 3.10.1. We used the existing root server at `10.98.98.1:5201` and the same relay client endpoint, source bound to `10.98.98.2`, as the [installed v0.1.0 baseline](t2-loaded-baseline-2026-11-29.md). Each TCP case lasted 20 seconds. The separate cases used eight streams; the simultaneous cases used eight and four streams **in each direction**, respectively. The exact client command was `iperf3 -c 10.98.98.1 -B 10.98.98.2 -p 5201 -P N -t 20 -J`, adding `-R` for root-to-relay or `--bidir` for simultaneous traffic.

Receiver goodput is the sum of the receiver rates for the streams in the indicated direction, not PHY rate. TCP retransmits are summed from the matching sender streams.

| Test | Installed v0.1.0 baseline (Mbit/s) | Candidate (Mbit/s) | Candidate retransmits |
| --- | ---: | ---: | ---: |
| Relay → root, separate, 8 streams | 1,432.05 | 1,446.13 | 0 |
| Root → relay, separate, 8 streams | 1,601.75 | 1,402.10 | 1 |
| Relay → root, simultaneous, 8 each way | 1,164.06 | 916.85 | 1 |
| Root → relay, simultaneous, 8 each way | 279.52 | 489.60 | 0 |
| Relay → root, simultaneous, 4 each way | 1,137.49 | 1,116.42 | 0 |
| Root → relay, simultaneous, 4 each way | 414.40 | 426.70 | 0 |

Paired source-bound ICMP probes ran every 100 ms in each direction from 04:01:37 to 04:04:37 UTC, covering all four TCP cases. Each returned **1,800/1,800**, zero loss, zero scheduler misses, zero late replies and `timing_valid=true`; maximum send lateness was 9.31 ms root-to-relay and 15.20 ms relay-to-root. Whole-trace RTT p50/p95/p99 was 2.247/4.444/6.991 ms root-to-relay and 2.036/4.482/7.736 ms relay-to-root. The following 2–18 second windows inside each iperf interval contain 160 probes per direction. RTT is round-trip; the windows are aligned to the whole-second timestamp in each iperf JSON, so the edges are approximate.

| Load case (UTC start) | Root → relay RTT p50/p95 (ms) | Relay → root RTT p50/p95 (ms) |
| --- | ---: | ---: |
| Relay → root (04:01:43) | 2.756 / 3.984 | 2.800 / 4.149 |
| Root → relay (04:02:12) | 2.674 / 4.254 | 2.773 / 4.386 |
| Simultaneous, 8 each way (04:02:42) | 3.169 / 7.371 | 3.049 / 6.416 |
| Simultaneous, 4 each way (04:03:08) | 3.025 / 5.337 | 2.912 / 7.925 |

After the runs, both executable and boot hashes were unchanged, both rollback hooks remained absent, root AP authorization and relay association were intact, and source-bound ICMP returned 3/3 each way. Root and relay overlay free space was 17,172 and 10,996 KiB. The baseline and candidate tests are short runs on the same link and endpoints, but were not randomized or repeated enough to attribute differences to the candidate. The separate reverse direction declined while the simultaneous reverse direction rose; bidirectional asymmetry remains. These are **router-to-router single-link** measurements, not client goodput, MLO throughput, a maximum achievable rate, roaming performance or a release-wide capacity guarantee. The candidate did not demonstrate the proposed 2.0–3.8 Gbit/s nearby-client target in this test.

Raw iperf JSON, both complete probe JSON files and final state snapshots are retained in ignored `build/loaded-22c49f1/raw/`. Their full SHA-256 values are in the adjacent [manifest](t2-22c49f1-loaded-comparison-2026-11-29.sha256).
