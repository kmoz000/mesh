# Root-only RPS control on the existing 6 GHz backhaul

Before the bilateral treatment, root T2 `.38` alone ran one guarded A/B/A on its `wmbh0` four RX queue RPS masks: `0 → b → 0`. Relay `.39` retained original `wmbhsta0` masks `0`, existing 6595 MHz/160 MHz association and routes. The relay supplied four temporary `iperf3` listeners bound only `10.98.98.2:5202–5205` behind an exact, locally timed `.1 → .2` TCP INPUT exception. Each phase ran four independent two-stream processes for six seconds per direction.

Root conservative common-window receiver goodput in Mbps:

| Phase | AP→relay | Relay→AP |
| --- | ---: | ---: |
| A1 | 1,577.228 | 1,606.918 |
| B, root masks `b` | 1,581.868 | 1,752.477 |
| A2 | 1,368.797 | 1,439.835 |

The root-only change moved softirq from its hot CPU2 but did not reach 2 Gbit/s. A1 and A2 varied substantially, so this test alone does not establish a stable throughput gain. The later separate bilateral test reached 2.45 Gbit/s with receive masks on both ends; see [the bilateral relay report](t2-backhaul6-both-rps-relay-2026-11-30.md). The [relay CPU/softnet/radio trace and cleanup receipt](evidence/t2-backhaul6-rps-relay-2026-11-30/) document the scoped receiver and unchanged backhaul. The temporary listeners and firewall exception were removed, and source-bound 6 GHz fallback ping passed 1/1 after cleanup.
