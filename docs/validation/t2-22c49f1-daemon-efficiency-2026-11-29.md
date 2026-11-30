# T2 candidate daemon process cost under one bidirectional load

On 29 November 2026 UTC, both Cyber Antennas T2 routers ran the committed
candidate from source commit `22c49f1`, executable SHA-256
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`.
Root `.38` retained boot `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and relay
`.39` retained boot `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`. The existing
EHT160/6595 MHz single-link route selected `br-lan` from `10.98.98.1` and
`wmbhsta0` from `10.98.98.2`. Pre/post source-bound ICMP returned 3/3 each
direction; post-test host overlay probes returned 5/5 per router. No daemon,
radio, route, or service setting was changed.

`tools/t2-process-sample.sh` read each daemon's `/proc/PID/stat`,
`/proc/PID/status`, file descriptor count, and `/proc/stat` about once per
second. It checked boot/PID during each sample and the executable hash before
and after. The first pilot sample hashed the whole executable each second;
its results were excluded because that observer work was avoidable. The final
sampler ran for about 20 seconds idle and 35 seconds around a 20-second
`iperf3 --bidir -P 8` run (04:15:53–04:16:13 UTC). CPU percentages below are
**one-core equivalent**: `100 × online_cores × Δ(process user+system ticks) /
Δ(total CPU ticks)` with four online cores. They describe `wmeshd` only,
not kernel, driver, `iperf3`, or whole-router power use.

| Node | Window | Elapsed | Process CPU | Median RSS | Observed RSS range | Lifetime peak RSS | FDs | Threads |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Root | Idle | 20.45 s | 0.93% core | 12,360 KiB | 12,048–12,680 KiB | 13,008 KiB | 16 | 8 |
| Root | Load envelope | 35.59 s | 0.56% core | 12,436 KiB | 11,708–12,692 KiB | 13,008 KiB | 16 | 8 |
| Relay | Idle | 20.46 s | 3.28% core | 13,260 KiB | 12,668–13,580 KiB | 15,100 KiB | 14 | 8 |
| Relay | Load envelope | 35.62 s | 2.36% core | 12,870 KiB | 12,256–14,364 KiB | 15,100 KiB | 14–15 | 8 |

An approximate 20-second CPU window aligned to the iperf start/end was
0.52% of one core on root and 2.31% on relay. The sampler's UTC header has
one-second resolution, so the 35-second envelope is the reproducible primary
figure. CPU did not rise above the preceding idle average in this one run;
the measurement does not prove that forwarding consumes no CPU outside the
daemon.

The source-bound relay client used the existing root server at
`10.98.98.1:5201`: `iperf3 -c 10.98.98.1 -B 10.98.98.2 -p 5201 -P 8 -t 20
--bidir -J`. Receiver goodput was **1,232.07 Mbit/s relay→root** and
**138.67 Mbit/s root→relay**, with zero TCP retransmits. The asymmetry is
substantially different from the earlier short candidate load run; these
single runs do not identify a cause or a maximum link rate. This is
router-to-router traffic, not client throughput or MLO.

Concurrent source-bound 100 ms probes returned **350/350 in each direction**,
with valid timing, zero scheduler misses, and zero late replies. Whole-trace
RTT p50/p95/max was 2.487/5.020/8.521 ms root→relay and
2.370/5.091/9.942 ms relay→root. In the central 2–18 seconds of iperf load,
160 probes each direction gave p95 RTT 5.625/5.909 ms, respectively.

Raw final CSV, probe JSON, iperf JSON, and router-created tar archives are
retained under ignored `build/efficiency-field/raw/{root,relay}`. The adjacent
[SHA-256 manifest](t2-22c49f1-daemon-efficiency-2026-11-29.sha256) verifies
the local copies; archive hashes matched their router-side values. This is a
single short load on one T2 pair, not a cross-device resource guarantee.
