# Ten protected 802.11v handoffs on T2 hardware

Released cameshd alpha.8 completed **10 of 10** alternating handoffs for a managed T2 client on 30 November 2026. Both isolated BSSIDs ran on the same root T2 radio at 2417 MHz and 20 MHz. The client ran on a second T2. In every attempt the target authenticated the client with WPA3-SAE and required protected management frames, then exchanged new TCP connection packets with it. The median gap between the last source and first target TCP SYN-ACK was **1.267 s**, with a range of **1.193–1.799 s**. The sample covers one client, two BSSIDs, one AP chassis, one channel and one firmware build. Physical cross-node roaming and uninterrupted application sessions remain separate qualifications. [Radio inventory](t2-root-cross-node-roaming-topology-2026-11-29.md)

| Attempt | Source → target | Target authorized with PMF after request (s) | Root TCP reply gap (s) |
| ---: | :--- | ---: | ---: |
| 1 | A → B | 0.44 | 1.277 |
| 2 | B → A | 0.54 | 1.238 |
| 3 | A → B | 0.54 | 1.193 |
| 4 | B → A | 1.02 | 1.743 |
| 5 | A → B | 1.01 | 1.799 |
| 6 | B → A | 0.54 | 1.279 |
| 7 | A → B | 0.42 | 1.257 |
| 8 | B → A | 0.54 | 1.298 |
| 9 | A → B | 0.57 | 1.252 |
| 10 | B → A | 0.53 | 1.235 |

The relay armed the released managed-roam monitor for each actual source before the root issued its invitation. The root read the target's neighbor report and advertised that candidate with preference 255. There was no disassociation deadline. Each source already authorized the station with PMF. The root then polled the target for authorization and PMF, while a separate listener on each BSSID recorded association changes. The 10 requests produced 10 source departures and 10 target arrivals. There was no additional association change before the final root check, 37.29 seconds after the tenth target arrival. The traffic stream ended earlier than that final authorization check. The unchanged production executable on both devices came from the ARM64 alpha.8 release, SHA-256 `f60b8a7f1dc14e44e7226d9fda8fe97b0f1d0b19f50306b02dd48b26ee9b3c66`. This campaign predates the alpha.9 late-ACK change. [Event log](evidence/t2-managed-protected-roam10-root-2026-11-30/btm-events) · [Final authorization](evidence/t2-managed-protected-roam10-root-2026-11-30/close)

The relay sent fresh source-bound TCP connects every 100 ms from 198.18.88.2 to the root at 198.18.88.1:5201. The root captured both directions separately on each BSSID, matched the exact station and bridge MACs, TCP port and acknowledgment number, and counted each SYN once. There were 794 matched pairs on A and 687 on B. Both captures reported zero kernel drops. The reply-gap measurement describes packets seen on AP interfaces. The relay recorded 1,376 successful connects in 1,500 scheduled attempts. All 124 missed deadlines occurred in ten runs of 11–17 attempts. A root-side SYN-ACK does not prove it reached the relay before its connection deadline. The target authorization time includes polling delay. [Full timings](evidence/t2-managed-protected-roam10-root-2026-11-30/attempts.csv) · [Packet analysis](evidence/t2-managed-protected-roam10-root-2026-11-30/analyze.py)

The fixture kept the root stock radio on channel 2 and added two socket-owned VIFs plus a private bridge. The relay temporarily aligned its idle radio by a guarded channel switch from channel 11. The short-lived fixture binaries extended only test lifetime limits. The released steering binary remained byte-identical. Independent router-local watchdogs covered SSH loss. After collection, the root removed the temporary bridge, both BSSIDs and credential stage. The stock radio, boot ID, wireless config digest, Ethernet carrier and active 6 GHz management path passed readback. [Baseline](evidence/t2-managed-protected-roam10-root-2026-11-30/baseline) · [Root cleanup](evidence/t2-managed-protected-roam10-root-2026-11-30/cleanup) · [Reproduction inputs and raw captures](evidence/t2-managed-protected-roam10-root-2026-11-30/)
