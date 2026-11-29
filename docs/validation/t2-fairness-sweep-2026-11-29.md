# Guarded T2 bidirectional egress sweep, 29 November 2026 UTC

This is a bounded router-to-router diagnostic on the installed `22c49f1`
single-link candidate, not a client throughput result or a deployed adaptive
policy. Both T2s remained at 6595 MHz on the previously verified 160 MHz
backhaul. Root and relay kept `/usr/sbin/wmeshd` SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`
and boot IDs `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. The root AP authorized the relay;
the relay supplicant reported `COMPLETED` at BSSID `02:03:7f:12:dd:df`.
Radio routes were source-bound to `10.98.98.1` on root `br-lan` and
`10.98.98.2` on relay `wmbhsta0`. Router-side overlay routing used
`wantastic0` over Ethernet; the host's route was still tunnel-dependent and
does not prove independent host management.

The relay's original `tc -d qdisc` was exactly `qdisc noqueue 0: root refcnt
2 ` (plus newline). The unchanged staged guard SHA-256 was
`47f559b8118f94729f2ad3382eb5755114dbea9a0653edbd558ee964611c0fa5`.
It armed a router-local 45-second rollback watcher before each temporary TBF
attachment, checked boot, interface, BSSID, routes and independent management,
then removed the TBF explicitly after each 15-second run. Four guard state
directories each contain a byte-identical baseline/restored `noqueue`
snapshot. No UCI, TDMA, radio, daemon, or persistent router setting changed.
Each trial used `tc tbf` with a 512 KB burst and 20 ms latency parameter;
those queue parameters may themselves affect the RTT result.

Fresh separate-direction, source-bound four-stream TCP receiver goodput was
**1,235.7 Mb/s relay→root** and **1,544.0 Mb/s root→relay** over 10 seconds
each. We predeclared three temporary caps as 60%, 70%, and 80% of the lower
measured capacity, rounded down to 25 Mb/s: **725, 850, 975 Mb/s**. The
order was 70%, 60%, then 80%, with 15-second unpaced brackets. Every run used
four TCP streams per direction and `iperf3 --bidir -J`; the saved JSON contains
the receiver goodput and retransmission fields.

| Run | Relay→root receiver | Root→relay receiver | Aggregate | Retransmits |
| --- | ---: | ---: | ---: | ---: |
| Unpaced before | 1,282.6 Mb/s | 294.2 Mb/s | 1,576.8 Mb/s | 0 |
| 850 Mb/s relay cap | 786.4 Mb/s | 803.4 Mb/s | 1,589.8 Mb/s | 0 |
| 725 Mb/s relay cap | 671.1 Mb/s | 854.0 Mb/s | 1,525.1 Mb/s | 0 |
| 975 Mb/s relay cap | 891.6 Mb/s | 671.7 Mb/s | 1,563.3 Mb/s | 0 |
| Unpaced after | 1,135.0 Mb/s | 413.8 Mb/s | 1,548.8 Mb/s | 1 |

The intended 100 ms router probes for this first sweep **did not start**:
BusyBox lacks `setsid`, as both saved launcher stderr files show. The sweep
has raw iperf JSON and `tc -s` snapshots, but no concurrent radio latency
trace. The independent host overlay monitor returned 420/420 replies from
each router over its 500 ms cadence. This does not replace a source-bound
radio probe.

We then ran one 850 Mb/s confirmation with `start-stop-daemon` launching both
100 ms source-bound probes. Their PIDs and command lines were verified live
before the guard attached. The phase markers bracket the 15-second shaped
load and the restored-unpaced 15-second load. Both completed probe files have
valid timing, 1,100/1,100 transmissions and replies, zero scheduler misses,
zero late replies, and the expected unchanged boot IDs. The host overlay
monitor returned 240/240 replies from each router.

| Confirmation | Relay→root | Root→relay | Aggregate | Root-source RTT p95/p99 | Relay-source RTT p95/p99 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 850 Mb/s cap | 786.6 Mb/s | 727.3 Mb/s | 1,514.0 Mb/s | 8.033 / 9.505 ms | 7.982 / 8.922 ms |
| Restored `noqueue` | 1,062.2 Mb/s | 462.8 Mb/s | 1,525.0 Mb/s | 5.471 / 6.726 ms | 5.782 / 8.299 ms |

The confirmation cap improved the weaker direction by 264.5 Mb/s while
aggregate goodput stayed within 1%. **Loaded RTT p95 rose** from 5.471 to
8.033 ms in the root-source probe and from 5.782 to 7.982 ms in the
relay-source probe. These are round-trip ICMP latencies, not one-way hop
delay. Phase markers have one-second UTC resolution; probe counts inside the
marked windows were 150 shaped and 160 unpaced per direction. The saved
confirmation `tc -s` snapshot shows 1,576,069,995 bytes, 422,002
overlimits and zero drops through the 850 Mb/s TBF. This demonstrates real
queue interception, not an aggregate-capacity increase.

One confirmation watcher log records `path_or_qdisc_drift at_second=25`
around the explicit restore interval. The available log cannot distinguish a
restore/watch readback race from a transient path check failure. All four
guard directories have a `restored` marker and byte-identical qdisc
snapshots; final read-only checks found `noqueue` on both routers, the same
association and binaries, and 3/3 source-bound radio pings each way. Do not
interpret the watcher event as proven absence of path drift.

The tested cap improves directional fairness only under this simultaneous
TCP load. It consumes one-way headroom and raises loaded RTT tails in the
valid confirmation, so it is **not** a production setting or a passing
efficiency/latency gate. A load-aware policy would need verified client
demand, independent latency and aggregate rollback, varied traffic mixes,
longer repetitions, and a router-local actuator guard before deployment.
No nearby-client rate, roaming performance, MLO survival, or wired failover
can be inferred from these router-to-router runs.

The [raw files](../../raw/fairness-sweep-20261129/) include iperf JSON,
both confirmation probes, phase markers, qdisc counters and guard receipts,
poststate snapshots, host monitors, the failed first probe launch logs and a
machine-generated [summary](../../raw/fairness-sweep-20261129/summary.json).
Hashes are in [the manifest](t2-fairness-sweep-2026-11-29.sha256); the exact
summarizer is [`tools/analysis/fairness-sweep-summary.py`](../../tools/analysis/fairness-sweep-summary.py).
