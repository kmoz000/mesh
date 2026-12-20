# T2 5 GHz client capacity with independent traffic processes

On 2026-11-30 a private WPA3-SAE, required-PMF station on root `.38` joined a temporary AP on relay `.39` at 5745 MHz/80 MHz. The path was one native over-air client hop to four `iperf3` servers on `198.18.88.4:5202–5205` inside a private namespace, all behind `cab88`. The client and server used MTU 1500. No Ethernet or second mesh hop carried the measured traffic, and the 6 GHz management link was untouched. Both test radios applied the proven 5000 Mbps QSDK TDMA envelope before peer admission and used independent local rollback timers; the actual relay peer and group read back 5000 Mbps. This cap is a test envelope, not a measured radio capability or production setting.

The actual QSDK peer table reported **RXNSS=4, TXNSS=4**, EHT80, 2402 Mbps last PHY rate in both directions, and about −32 dBm RSSI. MCS and guard interval were not supplied by this readback. Since the client radio and server CPU are both embedded T2 hardware, this comparison can identify a traffic-process contribution but cannot isolate a general consumer client limit.

Root measured unpaced six-second receiver goodput in both directions:

| Traffic treatment | Client→server | Server→client |
| --- | ---: | ---: |
| One `iperf3` process, eight TCP streams | 1,362.774 Mbps | 1,402.369 Mbps |
| Four independent processes, two streams each | **1,596.885 Mbps** | **1,425.570 Mbps** |
| Four independent processes, two streams each, `-Z` | 1,490.939 Mbps | 1,401.042 Mbps |

The four-process treatment improved upload by about 17% over one eight-stream process, while download changed by about 2%. It still did not reach the 2 Gbit/s goal. Relay `/proc/stat` samples showed a maximum 82.6% busy interval on the busiest core across the acquisition, without sustained 100% saturation. This does not prove CPU rather than airtime is the remaining bottleneck. The paired root report retains exact receiver JSON, common-window calculations, RTT and client CPU evidence.

A first private AP startup failed closed because this kernel changed the bridge MAC when its veth port joined, invalidating the helper's identity receipt. The receipt was corrected before the successful AP began transmitting; the fixture source now records the MAC after port admission. Root's first station guard expired before association and restored normally; both sides then rearmed fresh cap guards for the measured pair. These failures are retained as setup diagnostics, not throughput samples.

[Relay peer, TDMA, CPU and rollback evidence](evidence/t2-fronthaul5-parallel-relay-2026-11-30/) shows the authorized peer and exact restoration. The private AP, bridge, namespace, four servers, key and temporary scripts were removed. Relay stock `ath1` returned to 5580 MHz/80 MHz and exact TDMA tuple `1 0 30 64 0 1000`; boot ID stayed `ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, and the source-bound 6 GHz management ping passed 1/1 at 2.043 ms. The separate root report verifies its own restoration.
