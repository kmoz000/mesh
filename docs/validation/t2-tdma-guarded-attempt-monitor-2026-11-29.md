# Independent T2 TDMA attempt monitor, 29 November 2026 UTC

This read-only monitor accompanied the root wifi2 QSDK native TDMA A/B
attempt. At 04:29:10, both T2s retained the candidate `wmeshd` process SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`
and boot IDs `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` (root) and
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70` (relay). Both `eth0` ports had
carrier and the overlay interfaces were up. Root hostapd marked the relay
station authorized; relay WPA was completed on BSSID `02:03:7f:12:dd:df`.
The last observed management-agent checks were relay 04:19:38 and root
03:49:35, each reporting no newer release. An hourly root check was inferred
near 04:49:35; the guarded attempt ended before it.

A separate 20-second source-bound 100 ms baseline sent 200/200 probes in each
direction with valid timing and zero scheduler misses. Root-to-relay RTT
p50/p95/max was 1.745/2.776/4.311 ms; relay-to-root was
2.192/3.387/4.941 ms. The raw JSON SHA-256 values are
`46357eb1c33114895b04c5b47d3883d83f1af99e033f8aa790d1d46ae208893c`
and `4ac8ea21a5385dea98c5b9fbb3119f9903018cd021a9dfb985d7a3801e9b72f0`.

At 04:36:40 the guarded root write of native wifi2 TDMA cfg from
`1 0 5000 10 0 10` to `0 0 5000 10 0 10` returned a debugfs I/O error.
The guard restored or verified the enabled state. Independent readback at
04:37:37 showed **enabled=1**, group policy 0, limit 5000 Mbps, slot 10 ms,
guard 0 ms, and 10 slots. No disabled-state B throughput run occurred and no
further scheduler write was attempted.

Across the monitor through 04:38:06, host overlay ICMP returned 442/442
replies for each router with zero timeout. Source-bound 100 ms probes completed
35 consecutive 5-second batches per direction: **1,750/1,750 replies each**,
zero loss, zero two-sample no-answer runs, valid timing and no scheduler
misses. At 04:37:20 both boot IDs and candidate process hashes were unchanged;
management-agent PIDs remained root 9344 and relay 31638. Root AP station
authorization, relay WPA completion, and `eth0` carrier persisted.

The raw timestamped files are retained outside Git under
`build/rollout-monitor-20261129/` in the main worktree:

| File | SHA-256 |
| --- | --- |
| `tdma-ab-38-5s-batches.json` | `67f3c87dd12177cf85e68ca660e06b16c2f0da7e4567a1b6fc063f0b9aa8c9e6` |
| `tdma-ab-39-5s-batches.json` | `8e0bb635071ecc75c3c290b0c90642d39e4441e217df99dddd805d130fef1da3` |
| `host-overlay-38-tdma-ab.log` | `b8f0aabd4e77a6f87de6803c57e8c2e03c27350b635d0105e9caf2ae3d9f1ade` |
| `host-overlay-39-tdma-ab.log` | `714a84e9d677630d95937c69ecb46966bfe857958a98ecc3dbaebfd16a8985de` |

The source files concatenate 35 complete JSON batches followed by a terminal
interrupt marker; they are not a single JSON document. Host overlay RTT
includes the remote management tunnel and
must not be treated as Wi-Fi link latency. Since the driver rejected the off
state, this attempt provides a rollback and path-continuity result, not a
TDMA on/off performance comparison.
