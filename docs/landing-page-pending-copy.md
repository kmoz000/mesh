# Pending landing page copy

Apply this copy to the existing landing page design after the advertised feature acceptance gates have passing field results. Keep the public page's measured claims aligned with the release evidence.

- Hero heading: **CyberAntennas AI-Powered Wi-Fi Mesh**
- Hero description: **An adaptive Wi-Fi mesh protocol built for secure wireless networking.**
- SEO title: **CyberAntennas | AI-Powered Wi-Fi Mesh Protocol**

Update the page description, Open Graph and social titles, and structured data to match the final release evidence when publishing. Preserve the existing visual design.


**Measured throughput copy for the results section**

In a 5 GHz, 80 MHz test with two Cyber Antennas T2 routers, the station sent 1.35 Gbit/s and received 1.42 Gbit/s over WPA3 Wi-Fi. Raising the native QSDK TDMA speed limit on both radios produced the increase. Restoring the original limit brought both directions back to 30 Mbit/s. Each direction used four TCP streams for ten seconds. [Hardware measurements](validation/t2-5ghz-secure-throughput-2026-11-29.md)

On a separate single-hop 5 GHz test, a T2 acting as a WPA3 client reached 1.445 Gbit/s upload and 1.263 Gbit/s download at 80 MHz. The test used four TCP streams and a server on the peer AP’s private bridge. Loaded p95 round-trip latency was 16.96 ms on upload and 9.28 ms on download. [Client measurements](validation/t2-fronthaul5-real-station-2026-11-30.md)

With eight TCP streams split across four processes, a separate 5 GHz, 80 MHz run delivered **1.572 Gbit/s upload and 1.411 Gbit/s download** across the full test interval. The two T2s reported four spatial streams in each direction. Loaded p95 RTT was 35.58 ms on upload and 20.10 ms on download. [Client capacity and latency](validation/t2-fronthaul5-parallel-root-2026-11-30.md)

A T2 Wi-Fi client delivered 1.035 Gbit/s upload and 1.002 Gbit/s download through a relay over two wireless hops. The fronthaul used 5 GHz at 80 MHz and the backhaul used 6 GHz at 160 MHz. Loaded p95 round-trip latency stayed below 9.5 ms in both directions during the six-second runs. [Two-hop measurements](validation/t2-fronthaul5-routed6-2026-11-30.md)

On the existing 6 GHz, 160 MHz WPA3 backhaul, two T2 routers delivered **2.445 Gbit/s from AP to relay and 2.458 Gbit/s from relay to AP** in separate eight-stream TCP runs. Both routers distributed receive processing across spare CPU cores. Loaded p95 latency rose to **22.0 ms and 28.6 ms**, respectively. The original queue settings were restored after the trial. [Node-to-node TCP measurements](validation/t2-backhaul6-bilateral-rps-root-2026-11-30.md)

With the same two routers and receive steering active, pacing each of eight TCP streams at 270 Mbit/s delivered **2.152 Gbit/s AP to relay and 2.150 Gbit/s relay to AP**, in separate runs. Loaded p95 round-trip latency was 10.506 ms and 9.991 ms respectively. All 81 scheduled probes in each paced window received replies. [Paced backhaul measurements](validation/t2-backhaul6-paced-root-2026-11-30.md)

**Measured wired failover copy for the results section**

On two CyberAntennas T2 routers, a WPA3 Wi-Fi client stayed on the same TCP connection through ten physical Ethernet outages and ten recoveries. With the published alpha.8 release, new connections received replies over the wireless backhaul within 0.777 seconds of every loss and over Ethernet within 4.847 seconds of every restore. The longest gap between replies on the established connection was 1.948 seconds. These measurements cover the tested two-node profile. [Hardware measurements and packet captures](validation/t2-production-air-client-root-2026-11-30.md)

A separate full-size TCP run used the native links’ 1,500-byte MTU. A real Wi-Fi client reached 29.69 Mbit/s up and 30.07 Mbit/s down across wireless backhaul with the 2.4 GHz fronthaul capped at 30 Mbit/s. [Default-MSS throughput](validation/t2-production-air-client-mtu-root-2026-11-30.md)

**Measured client handoff copy**

A managed T2 station completed all ten requested WPA3-protected handoffs between two network identities on the same AP radio. The access point measured a median TCP reply gap of 1.267 seconds. The longest gap measured by the client was 1.801 seconds. Roaming between physically separate access points still requires a field result. [AP packet captures](validation/t2-managed-protected-roam10-root-2026-11-30.md) · [Client measurements](validation/t2-protected-roam-ten-relay-2026-11-30.md)

**On-device learning**

Each relay learns from its own deterministic link-health rules. On a T2 relay, the adaptive model agreed with 16 of 17 healthy readings, up from zero for the frozen model. In alpha.15, a local learning update took a median of 3.1 microseconds on that relay. In a separate congestion trial, a traffic counter gave the same two early warnings as the congestion model and fewer false alarms. The mesh uses deterministic rules for recovery. [On-device measurements](validation/t2-live-rule-prior-2026-11-30.md) · [Congestion forecasts](validation/t2-congestion-transfer-2026-11-30.md)

In 2,400 held-out simulated Wi-Fi mesh episodes, the revised learner matched the current link-health rule on 97.60% of eligible readings. Agreement on degrading links rose from 66.90% in alpha.15 to 77.63%. Those figures measure simulated link classification. On the two physical T2s, this comparison covered healthy readings only. [Simulation and live router results](validation/t2-local-rule-memory-2026-11-30.md)

**Wi-Fi client throughput**

Across separate single-hop 5 GHz, 80 MHz Wi-Fi 7 tests at MTU 1500, a T2 client reached **1.685 Gbit/s upload** and **1.658 Gbit/s download**. At peak upload the loaded round-trip latency was 35.1 ms at the 95th percentile. The driver reported four spatial streams and used MCS 11 for most transmissions. [Direct client measurements](validation/t2-fronthaul5-direct-2026-11-30.md) · [Peak download measurement](validation/t2-fronthaul5-mtu-root-2026-11-30.md)
