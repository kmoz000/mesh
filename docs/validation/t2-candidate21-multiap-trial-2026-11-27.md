# Candidate21 guarded Multi-AP trial on QSDK T2

Root ran candidate21 daemon SHA-256 `699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c` with its root AP service/helper payload. Relay retained candidate20. Both routers were reached over Ethernet SSH via the other router. Root Multi-AP AP guard, relay 149/80 CSA guard, dedicated Multi-AP SAE station guard, and isolated `10.99.99.0/30` L3 guards all started with local watchdogs.

The relay `wmbhsta1` associated and `iw dev wmbhsta1 info` reported `4addr: on`. Root hostapd reported the station authenticated, associated, and authorized. A root-to-relay source-bound probe delivered **0/300** replies at 100 ms for 30 seconds. The original 6 GHz link delivered **50/50** during the trial. Eleven one-second root-to-relay pings also received zero replies. This direction is confounded by relay INPUT firewall policy DROP; it cannot establish a four-address transport failure.

The root neighbor table showed `10.99.99.2` at relay station MAC `06:03:7f:12:46:46` in `STALE` state; relay showed `10.99.99.1` at root bridge MAC `e0:5d:54:4b:e6:cf` in `DELAY` state. Two synchronized 10-second ARP captures on root `wmbh1`/`br-lan` and relay `wmbhsta1` contained no ARP packets; these captures therefore do **not** localize the data-plane drop. The raw PCAPs and probe JSON are under `build/t2-candidate21-multiap/`.

All trial guards were explicitly stopped before their watchdog deadlines. Root AP config keys returned to their prior absent state; the root 5 GHz AP remained enabled. Relay wifi1 returned to 116/80, dedicated `wmbhsta1` was absent, temporary `/30` addresses were gone, the original 6 GHz station remained completed, Ethernet default routes and boot IDs were unchanged, and the root candidate21 daemon remained installed.

## Directional repeat

A fresh guarded trial used the same root candidate21 Multi-AP AP and relay Multi-AP four-address STA, with fresh v2/v6/v11 guard run directories. The isolated relay-to-root direction, matching the previous candidate20 three-address test, passed **5/5** source-bound pings and **300/300** packets at 100 ms over 30 seconds. Simultaneous PCAPs on relay `wmbhsta1`, root `wmbh1`, and root `br-lan` show ICMP requests and replies for the final sequence numbers. Raw captures, counters, firewall snapshots, and probe JSON are in `build/t2-candidate21-multiap/multiap21icm-*.tar.gz`. All guards were again stopped explicitly in reverse order.

This proves direct four-address 5 GHz IP transport in the relay-to-root direction on this hardware pair. It does not prove downstream client forwarding, wired failover, MLO survivor behavior, repeated faults, or the full production qualification gates. Stable release remains unqualified.

After a temporary overlay SSH interruption, independent Ethernet SSH access was re-established through the relay. A read-only check confirmed unchanged root and relay boot IDs, the candidate21 root daemon hash, absent Multi-AP/WDS trial keys, absent `10.99.99.x` address and dedicated station, enabled root 5 GHz AP, completed relay 6 GHz association, and Ethernet default routes. The original 6 GHz root-to-relay path replied to 3/3 additional source-bound pings.
