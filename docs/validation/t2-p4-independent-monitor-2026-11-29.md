# Independent P4 path monitor, 29 November 2026 UTC

This read-only monitor covered the one bounded P4 bidirectional TCP run,
reported by the load operator as 04:51:12–04:51:36 UTC on the two QSDK T2s.
The root `wantasticd` updater checked at 04:48:35 and reported no newer
release; neither management-agent process restarted during this window.

| Probe | Root `.38` | Relay `.39` |
| --- | ---: | ---: |
| Host overlay ICMP, 04:50:57–04:53:27, 1 s interval | 150/150 replies, no timeout | 150/150 replies, no timeout |
| Source-bound backhaul ICMP, 100 ms interval in 21 completed 5 s batches | 1,050/1,050, valid timing | 1,050/1,050, valid timing |

The source-bound monitors had zero lost samples, zero scheduler misses, and
zero two-sample no-answer runs in either direction. At 04:53:07, both router
boot IDs remained `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` (root) and
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70` (relay). Both running `wmeshd`
executables still hashed
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
Root hostapd marked the relay station authorized, relay WPA was completed on
`02:03:7f:12:dd:df`, and both `eth0` ports had carrier and their expected
default routes. The management-agent PIDs remained root 9344 and relay 31638.

Raw files are retained outside Git under
`build/rollout-monitor-20261129/` in the main worktree:

| File | SHA-256 |
| --- | --- |
| `p4-source-38-5s-batches.json` | `ba0253def0a13af0d0a9e38b05721741bb6abb9919e7aa448ec0d07bf5ad7d00` |
| `p4-source-39-5s-batches.json` | `73dfbb1c5a99a5858236ee57b19ee0961a2569f7473a749677dd81a43767ae10` |
| `host-overlay-38-p4.log` | `b6edffcf2650df78de33c686957bc7bd29d3f6c2e50f2f49cad9fb0e4a9ab093` |
| `host-overlay-39-p4.log` | `5537f475459a69f9cfeb094ef6b25d72f264bfc19ea1aac09e2f07dcb7889c26` |

The source files concatenate complete JSON batches followed by a terminal
interrupt marker. Host overlay RTT traverses the remote management tunnel,
so these probes establish path continuity and management reachability, not
client throughput or Wi-Fi hop latency.
