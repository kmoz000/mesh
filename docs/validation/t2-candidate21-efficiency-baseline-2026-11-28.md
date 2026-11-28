# Candidate21 T2 efficiency baseline — 2026-11-28

This is a read-only, light-traffic baseline on the existing 6 GHz backhaul. No radio, route, configuration, service, or fault state was changed. It does **not** satisfy the production prediction and efficiency gate, which requires measurements under traffic and fault runs and labelled real RF histories.

## Identity and method

Both routers ran `/usr/sbin/wmeshd` ELF SHA-256 `699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c` throughout 50 samples from 18:55:08 to 18:56:03 UTC. Root boot ID was `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`, PID 2289; relay boot ID was `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, PID 15948. Neither identity changed during sampling.

At roughly one-second intervals the collector recorded `/proc/uptime` (monotonic, centisecond precision), process user plus system ticks from `/proc/PID/stat`, VmRSS, VmHWM, thread count, and backhaul interface byte counters. CPU percentage below assumes Linux `USER_HZ=100` and expresses one logical CPU, computed as `(delta process ticks / 100) / delta uptime × 100`. The 10-second pre-probe window was followed by a 30-second root-to-relay ICMP probe at 100 ms spacing. Probe phase CPU uses samples 10 through 40; phase boundaries are approximate because SSH startup and shell sampling add jitter.

| Device | Pre-probe CPU | Probe CPU | RSS range | VmHWM maximum | Probe-window backhaul RX / TX bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Root | 0.70% | 0.69% | 8,928–9,580 KiB | 9,608 KiB | 17,302 / 16,036 |
| Relay | 1.50% | 1.57% | 8,920–10,144 KiB | 10,580 KiB | 17,740 / 13,572 |

The root probe sent 300 ICMP requests from `10.98.98.1` to `10.98.98.2` at 100 ms intervals; all 300 received replies. RTT was 1.538 ms minimum, 1.760 ms median, 3.305 ms p95, 4.448 ms p99, and 5.134 ms maximum. The probe records root boot ID and monotonic send/reply timestamps. ICMP round-trip time includes radio and kernel processing and does not isolate daemon packet processing latency.

## Scope against release gate

This run shows low daemon resource use and no probe loss on a lightly loaded, healthy link. It supplies no loaded-throughput profile, fault profile, daemon per-packet processing latency, model precision or calibration on real RF histories, or basis for replacing Go with C. The production gate in [t2-qualification-gates.md](t2-qualification-gates.md) remains open.

Raw evidence and the exact collector are in [evidence/candidate21-efficiency](evidence/candidate21-efficiency/): `root-samples.tsv`, `relay-samples.tsv`, `probe.json`, `collection.json`, three stderr files, and `collect.py`.
