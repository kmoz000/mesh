# Next T2 capacity experiment: aligned QSDK and path telemetry

This is a **proposed, traffic-only diagnostic**, not a completed test or a
production tuning policy. Keep both installed radios at their verified EHT160
association. Do not write TDMA cfg, radio width, qdisc, routes, UCI, or daemon
state. The two T2s can establish router-to-router behavior; a nearby 2×2
client and independent wired server are still required for client throughput.

## Why this experiment

| Existing evidence | Consequence |
| --- | --- |
| Separate-direction TCP receivers reached about 1.24–1.54 Gbit/s, while unpaced four-stream bidirectional TCP repeatedly favored relay→root (about 1.09–1.28 Gbit/s versus 0.29–0.41 Gbit/s). [Profile](t2-tcp-path-profile-2026-11-29.md), [sweep](t2-fairness-sweep-2026-11-29.md) | Capacity is load-direction dependent; the configured TDMA limit or idle PHY rate is not a usable sender budget. |
| Traffic-generator pacing at 200 Mbit/s per stream produced about 0.80/0.80 Gbit/s and lower direct-radio RTT p99 than its unpaced brackets. [Pacing sweep](t2-tcp-pacing-sweep-2026-11-29.md) | Pacing is a useful diagnostic perturbation, but does not control arbitrary clients. |
| An 850 Mbit/s relay TBF produced about 0.79/0.73 Gbit/s versus restored 1.06/0.46, but direct-radio p95 RTT worsened from 5.47/5.78 to 8.03/7.98 ms. [Fairness sweep](t2-fairness-sweep-2026-11-29.md) | Do not ship the tested qdisc cap as an efficiency improvement. |
| During a 1.445 Gbit/s one-way load, direct-radio p95 was near 4 ms but management-overlay p95 rose to about 59 ms; whole-system CPU was not saturated. [CPU/path run](t2-throughput-cpu-2026-11-29.md) | Measure both paths concurrently; direct radio alone cannot qualify mesh control latency. |
| Root QSDK TDMA cfg read `1 0 5000 10 0 10`; drops were zero, but slot/quota deltas were valid in only 1/40 load windows. A TDMA cfg write returned `EIO` and left state unchanged. [Read-only counters](t2-tdma-readonly-2026-11-29.md), [write attempt](qsdk-native-tdma-live-ab-2026-11-29.md) | Preserve native TDMA settings. Queue output/drop deltas can be observed; slot utilization cannot be used as a controller input yet. |

The highest-value unresolved question is **where the loaded delay and
directional collapse appear**: driver queue, changing radio service rate,
host/transport path, or the management overlay. Prior tests did not align all
four observations in the same windows.

## One guarded A/B/A trial

1. Record root and relay boot IDs, exact daemon hashes, root authorized STA,
   relay BSSID, 6595 MHz/EHT160, source-bound radio routes, TDMA cfg and
   `noqueue`. Check each before every load and after the run. Management SSH
   reaches an overlay with a tunnel-dependent host route; it is not an
   independent physical recovery path.
2. Start and verify 100 ms source-bound radio and `wantastic0` probes from
   both routers before traffic. Record phase markers with monotonic time and
   check probe scheduler misses. Sample the QSDK cfg/stats at 500 ms on root,
   and sample both peers' observed station PHY rate, MCS/NSS availability,
   width, signal, retry/error counters, qdisc/netdev counters and CPU at the
   same cadence. Preserve raw readbacks and sample validity. Map QSDK TX/RX
   direction only after checking its root-side station identity; do not
   equate the parser's `queue bytes` field with instantaneous occupancy until
   driver semantics are verified. Use deltas of cumulative outbound bytes and
   drops; exclude stalled slot/quota counters from conclusions.
3. Measure fresh separate-direction receiver goodput with identical
   `iperf3` stream count. Derive B's per-stream sender target from this run:
   `floor_to_25M(0.65 × min(separate receiver goodput) / 4)`. This is a
   traffic-generator setting, not a radio or production threshold. If a
   sender cannot hold its requested rate, record delivered rate and mark B
   invalid rather than calling it a capacity limit.
4. Run three 15-second four-stream bidirectional TCP phases, A1 unpaced,
   B paced at that derived per-stream target in both directions, A2 unpaced.
   Repeat the triplet three times if the invariant and probe gates hold.
   Keep the same source addresses, port, endpoint roles, and interphase
   cool-down. Save receiver JSON and per-phase counters. A local deadline
   terminates each traffic generator; there is no persistent actuator to
   roll back.

Abort the trial on changed association/BSSID/width, daemon or boot identity,
route, TDMA cfg, qdisc, missing source-bound probe, missing queue readback,
or management discontinuity. Stop load and retain the evidence. A traffic
result after an abort does not qualify a tuning decision.

## Predeclared decision gates

The trial is **diagnostically valid** only if all three triplets have complete
receiver JSON, at least 95% scheduled samples on each telemetry stream, zero
probe loss or scheduler misses, stable path invariants, and no unexpected
driver queue drops. If the A phases do not reproduce reverse-direction
collapse in at least two triplets, report the current condition as
nonreproducible and stop.

A paced B phase qualifies for a *follow-up actuator design* only if, in each
valid triplet, its weaker receiver direction improves by at least 25% over
the better of the two adjacent A weaker directions, aggregate receiver
goodput remains at least 95% of the lower adjacent A aggregate, and both
direct-radio and overlay p95/p99 RTT are no worse than the worse adjacent A
by more than 10%. These are comparative decision gates, not advertised
performance targets. One miss fails the combined efficiency/latency gate.

Correlate each phase's delivered goodput and RTT with valid QSDK outbound
byte/drop deltas and observed PHY width/rate. If queue readback or direction
mapping is ambiguous, label the mechanism unresolved. A passing B still
only justifies designing and separately guarding a demand-aware per-flow
controller; it does **not** authorize a static TBF cap or QSDK TDMA write.
If B fails or radio rates remain stable while overlay RTT alone expands,
investigate the host/tunnel send path before changing the RF scheduler.
The known 320 MHz trial brought little throughput gain and later lost the
relay association, so width increase is outside this experiment.
