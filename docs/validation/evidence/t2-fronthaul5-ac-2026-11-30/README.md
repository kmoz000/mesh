# Standard-MTU 5 GHz TCP across WMM access categories

| Phase | Direction | Receiver Mbit/s | p95 RTT ms | TCP retransmissions | Prespecified AC-share gate |
|---|---|---:|---:|---:|---|
| A1 | up | 1669.0 | 35.61 | 0 | yes |
| A1 | down | 1661.0 | 41.55 | 0 | yes |
| B | up | 1491.2 | 78.37 | 0 | no |
| B | down | 1481.2 | 87.56 | 0 | no |
| A2 | up | 1681.2 | 38.24 | 0 | yes |
| A2 | down | 1634.6 | 26.04 | 0 | yes |

Up is the independent T2 station sending, down is the relay sending. Goodput uses the combined application bytes at the four receivers over the station’s monotonic elapsed interval covering all four two-stream processes. RTT uses separate source-bound 10 Hz ICMP probes. Only B requested CS4 on two processes. Each directional qualification uses wireless access-category packet counters at the data sender and receiver. The results capture both contention and queue behavior. They do not identify the number of negotiated Block Ack sessions or the peer BA window.

## Interpretation

With four CS4-marked and four Best Effort streams, upload goodput fell 10.6–11.3% versus the ordinary brackets and download fell 9.4–10.8%. Loaded p95 RTT roughly doubled or tripled. Every one of the six tests reported zero TCP retransmissions and zero missing ICMP replies. The common-window target of 2 Gbit/s was missed in every window. The fastest ordinary upload was 1.681 Gbit/s and the fastest ordinary download was 1.661 Gbit/s.

The physical treatment moved packets into the Video category at both peers in both directions. Only 2.7% of upload and 4.0% of download packets remained in Best Effort. Both marked windows therefore failed the preregistered minimum 10% share for each category. They measure strong prioritization and starvation, rather than the capacity of two comparably loaded queues. The four Best Effort streams received just 30.44 MB in upload and 43.71 MB in download against roughly 1.1 GB for the four CS4 streams in each direction. This evidence does not support marking throughput traffic CS4 or forcing aggregation settings.

The last A2-download receiver window closed at station uptime 341944.51. Both endpoint scripts required the exact native 5000 Mbit/s config and all four private RPS masks d at each boundary. The final relay snapshot completed at uptime 350867.13 and the explicit cleanup then restored 30 Mbit/s. The admission snapshots established 5745/80 and native peer/group 5000 on the relay. The root's local station-side TDMA map had no group, so no local per-peer limit was inferred. The station's stock VAP reported different numeric transmit power in separate preflights while retaining its configuration; the runner never set TX power.

## Traffic classification

- up station, best-effort 21,274, background 0, video 759,655, voice 0.
- up ap, best-effort 21,274, background 0, video 759,655, voice 0.
- down station, best-effort 31,452, background 0, video 757,175, voice 0.
- down ap, best-effort 31,444, background 0, video 757,175, voice 0.

## Earlier endpoint and aggregation evidence

All 24 earlier standard-MTU iperf records requested TOS 0. Between the first and last peer snapshots, 2,977,884 transmitted and 3,037,027 received packets advanced the station’s Best Effort counter. The three other access categories each advanced by zero in both directions. Replacing the six common timing brackets with sums of individually reported receiver rates gives a maximum of 1.700 Gbit/s. Root per-core busy time averaged at most 38.9–50.9% on the busiest core in each bracket. This leaves the 2 Gbit/s deficit present under either timing convention. Native aggregation getters are configuration values; the driver exposed no verified per-peer BA window in the captured data. [Earlier paired evidence](../../t2-fronthaul5-direct-2026-11-30.md) · [Aggregation control audit](../../t2-aggregation-abi-gate-2026-11-30.md)

The first setup reached A1 in both directions and B on upload. Its service watchdog expired during B download after an ownership preflight and host disk shortage delayed admission. Both devices restored before the complete campaign. The partial attempt is archived separately. WPA3/PMF, 5745 MHz/80 MHz, MTU 1500, the 5000 Mbit/s admission limit and private RPS settings were the same across the complete bracket. No radio power, MCS, aggregation or production QoS mapping was changed. Site placement was not independently verified. [Frozen protocol](protocol.md) · [Partial raw results](partial.tgz) · [Complete raw results](complete.tgz) · [Receiver and category totals](result.json)

Replay from the repository root with `d=docs/validation/evidence/t2-fronthaul5-ac-2026-11-30; o=$(mktemp -d); tar xzf "$d/complete.tgz" -C "$o" && python3 tools/t2-fronthaul5-ac/score.py "$o" | diff - "$d/result.json"`. The archive contains four individual TCP JSONs per window, source-bound RTT samples, common-window clocks, and before/after per-peer AC and CPU counters on both routers.
