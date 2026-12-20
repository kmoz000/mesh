# Routed service after MLD disconnection or AP member disable

In an ARM64 OpenWrt guest, the previous agent kept the dedicated IPv4 route on a disconnected MLD and lost all 319 probes after the fault. The updated agent verified the existing standby and moved the route. Both station VIFs retain their ifindex, hardware address and PHY. Returning to the MLD requires an active multi-link association and an independent source-bound TCP service check.

| Fault | Time to verified standby | ICMP replies after verified move |
|---|---:|---:|
| Disconnect an associated MLD from its supplicant | 2.39 s | 269/269 |
| Start agent with MLD already disconnected | 2.28 s | 294/294 |
| Disable AP member 0 | 2.40 s | 269/269 |
| Disable AP member 1 | 2.43 s | 268/268 |

Each row ran the normal agent in a fresh two-member OWE/PMF hwsim association with an independently associated SAE standby on a different PHY. For the cold case, the fixture disconnected the MLD before agent launch. The marker records the first observation after process launch. For the member cases, hostapd accepted a DISABLE command for the selected AP member and the station still reported an MLD at readback. Traffic recovered over the separate standby. These measurements cover routed service continuity via fallback. Native single-member forwarding on physical T2 radios remains unqualified.

A 50 ms source-bound ICMP stream ran independently for 17 s per case. Timing uses guest monotonic timestamps, 100 ms polling for completion, and a 20 ms boundary exclusion for the post-change packet counts. The stock comparison used the preceding route-worker executable built from 2c5d817. The four treatment runs used an executable built from the working tree with the runtime sources committed at a370b72. Its SHA-256 was `880eda324b2d95ed9be26188bd3e1b22fc42f1864ab1140507e5380e25e4887b`. [Per-case totals](results.json)

To reproduce, use the [dedicated OpenWrt guest prerequisites and binary locations](../agent-service-route-2026-11-30/README.md). Invoke `sh guest.sh disconnect`, `sh guest.sh cold`, `sh guest.sh disable0` and `sh guest.sh disable1` separately on that guest. Copy `/tmp/ca-mld-drop/` out after each completed run. The fixture removes its namespaces and ephemeral key before returning. The per-case directories here retain independent packet timestamps, route readback, association snapshots and the agent log.
