# Both-end receive processing on the existing 6 GHz backhaul

A final guarded A/B/A test used the unchanged production 6595 MHz/160 MHz link between root `.38` and relay `.39`. Four independent `iperf3` processes with two streams each sent one six-second transfer per direction per phase. In A1 and A2, all four receive queue RPS masks on each private test VAP read `0`; in B, each read `b`, distributing receive processing among CPUs 0, 1 and 3. The radio, associations, routing and permanent configuration were unchanged. Both routers had independent local rollback watchers, exact netdev/boot/config identity readbacks, and an Ethernet management path. The relay hosted temporary listeners bound to `10.98.98.2:5202–5205` behind an exact source/interface/port INPUT rule.

Root conservative common launch-to-finish receiver goodput:

| Phase | AP→relay | Relay→AP | Loaded RTT p95, both directions |
| --- | ---: | ---: | ---: |
| A1, masks `0` | 1,511.837 Mbps | 1,533.547 Mbps | 5.325 / 7.119 ms |
| B, masks `b` | **2,445.015 Mbps** | **2,458.249 Mbps** | **22.019 / 28.648 ms** |
| A2, masks `0` | 1,474.749 Mbps | 1,560.830 Mbps | 4.506 / 7.241 ms |

This exceeds 2 Gbit/s on **this router-to-router backhaul and workload** in both directions, with a clear A/B/A throughput reversal. It does not show 2 Gbit/s on a consumer client, a two-hop mesh path, or simultaneous bidirectional throughput. The B phase had higher latency and 153 TCP retransmissions in relay→AP, versus zero in A1/A2 relay→AP. A deployment setting requires a latency/throughput policy and broader repeatability; the treatment was fully removed after the experiment.

The relay [1 Hz CPU, softnet and PHY trace](evidence/t2-backhaul6-both-rps-relay-2026-11-30/rps-monitor.txt) covers all six transfers. Approximate alignment to root phases (±1 s clock anchor) showed relay cpu2 busy about 97% in baseline reverse phases; with B it fell to about 36–75% while work spread across the other cores. Softnet drop and time-squeeze counters did not rise in these sample windows. Relay last-used PHY rates during load were typically 4211.2 Mbps RX and 6376.0 Mbps TX, without a rate change that explains the large goodput difference. The root companion report has exact receiver JSON, per-phase apstats and CPU accounting.

[Relay guard receipt](evidence/t2-backhaul6-both-rps-relay-2026-11-30/guard/) and [final restoration](evidence/t2-backhaul6-both-rps-relay-2026-11-30/final-restore.txt) show all four `wmbhsta0` masks returned to `0`, temporary listeners/INPUT rule and both private stages removed, boot unchanged, and source-bound fallback ping 1/1 at 2.918 ms. The existing wildcard `:5201` service remained available.
