# T2 capability and queue A/B/A trial — 29 November 2026 UTC

**Decision: diagnostic valid; production actuator gate failed.** Both T2s
stayed on the verified 6595 MHz/EHT160 backhaul throughout three traffic-only
A/B/A triplets. No radio, QSDK TDMA cfg, qdisc, route, UCI, daemon, or other
persistent configuration was changed. The test measures router-to-router TCP
and source/device-bound ICMP, not nearby-client throughput or roaming.

The [predeclared experiment and gates](t2-capability-queue-next-trial-2026-11-29.md)
were scored with [`t2-capability-queue-summary.py`](../../tools/analysis/t2-capability-queue-summary.py).
The complete valid [raw campaign](../../raw/t2-capability-queue-20261129T165328Z/)
contains every iperf3 JSON, phase marker, before/phase/after state snapshot,
four ICMP traces, two host samplers, 500 ms QSDK deltas, startup receipts and
the generated [`summary.json`](../../raw/t2-capability-queue-20261129T165328Z/summary.json).
All retained raw files are covered by the [SHA-256 manifest](t2-capability-queue-2026-11-29.sha256),
verified with `shasum -a 256 -c docs/validation/t2-capability-queue-2026-11-29.sha256`.
The earlier [full campaign](../../raw/t2-capability-queue-20261129T164034Z/)
is retained but **unqualified**: BusyBox rejected `sleep 0.5`, causing its host
samplers to finish before traffic, and its older installed probe did not report
timing validity or scheduler misses. Three smaller pretraffic aborts are
preserved as [probe-version](../../raw/t2-capability-queue-20261129T163914Z/),
[transient SSH authentication](../../raw/t2-capability-queue-20261129T164854Z/),
and [incorrect startup cadence check](../../raw/t2-capability-queue-20261129T165049Z/)
receipts. The corrected sampler used `/bin/usleep 500000` and was verified
against router uptime before load.

## Valid campaign

Fresh separate-direction four-stream receiver goodput was at least 1,316.9
Mbit/s, so the predeclared formula selected 200 Mbit/s per stream for B. The
root and relay kept boot IDs `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, and both daemon SHA-256 values
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
Root authorized relay STA `00:03:7f:12:1b:1b`; relay stayed associated to
BSSID `02:03:7f:12:dd:df`; radio routes, `noqueue`, management overlay routes,
and TDMA cfg remained stable. The cross-built probe SHA-256
`fa250be3d249529ca312ce7e37ed449504d04da50de55469854114d3c82189d0`
matched on both routers and bound both source address and device.

| Triplet and phase | Relay→root receiver | Root→relay receiver | Aggregate | Root/relay direct-radio p95 RTT | Root/relay overlay p99 RTT |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 A1 unpaced | 1,064 | 446 | 1,509 | 6.06 / 5.66 ms | 49.77 / 50.14 ms |
| 1 B paced | 800 | 793 | 1,593 | 6.79 / 6.32 ms | 18.25 / 17.55 ms |
| 1 A2 unpaced | 1,332 | 129 | 1,461 | 4.77 / 4.94 ms | 36.12 / 34.97 ms |
| 2 A1 unpaced | 1,345 | 126 | 1,471 | 5.53 / 5.31 ms | 38.26 / 35.77 ms |
| 2 B paced | 800 | 800 | 1,600 | 6.28 / 6.17 ms | **432.29 / 391.01 ms** |
| 2 A2 unpaced | 1,118 | 409 | 1,527 | 6.06 / 5.84 ms | 35.84 / 33.84 ms |
| 3 A1 unpaced | 1,357 | 132 | 1,489 | 5.05 / 5.26 ms | 38.16 / 40.36 ms |
| 3 B paced | 799 | 745 | 1,544 | 6.12 / 6.11 ms | 31.51 / 33.81 ms |
| 3 A2 unpaced | 1,278 | 216 | 1,494 | 5.64 / 5.31 ms | 40.27 / 40.96 ms |

Rates are Mbit/s and RTT values are round-trip ICMP, not one-way hop delay.
All four 100 ms probes sent and received **3,300/3,300** packets with zero
loss, zero late replies, zero scheduler misses and `timing_valid=true`.
Root and relay host samplers each completed 660 snapshots, with 96.7% and
96.0% of their scheduled 500 ms cadence respectively. The root QSDK sampler
provided 30/30 valid byte and drop windows per 15-second phase, stable cfg,
and zero TX/RX driver queue drops. TDMA quota was valid in only 0–2 of 30
windows per phase, so it remains unusable as a scheduler-efficiency measure.

The weak TCP direction improved in every B phase and aggregate goodput was
no lower than either adjacent A phase. **All three B phases failed the
combined latency gate.** Direct-radio p95 or p99 exceeded the predeclared
10% tolerance in triplets 1 and 3; triplet 2 had the marked overlay p99
spike. In triplet 3, two root→relay paced sender streams averaged
only 168.7 and 180.8 Mbit/s against the requested 200 Mbit/s, so that B phase
also cannot be treated as a full-rate pacing result. The earlier unqualified
campaign had lower overlay RTT in B, which shows why one favorable run cannot
establish a production latency claim.

QSDK root driver queue output followed the traffic imbalance: in triplet 3
A1 it recorded about 0.281 GB TX and 2.443 GB RX, versus 1.369/1.471 GB in
B. This is aligned counter evidence, not proof of TDMA causation or queue
occupancy. Radio width readback stayed EHT160 on every sample. Station PHY
rate varied while signal stayed roughly −46 to −41 dBm; QSDK `iw` did not
expose MCS/NSS, and last-used PHY rate is not delivered TCP capacity.

## Operational conclusion

The measured contention is real under simultaneous router TCP, and test
sender pacing can improve directional fairness. The required latency gate
failed, so this trial does **not** qualify a static cap, native TDMA write,
320 MHz width change, or automated production actuator. The management
overlay uses a tunnel-dependent host route and cannot serve as independent
physical recovery. A future controller would need a separate guarded
implementation and repeatable radio **and** overlay latency qualification;
client throughput still requires a nearby client and independent wired
endpoint.

After collection, all bounded trial processes had exited on both routers;
their exact `/tmp/wmesh-capqueue-*` trial directories and the staged probe
binary were removed. Final readbacks retained the original boot IDs and
daemon hashes.
