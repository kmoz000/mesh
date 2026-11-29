# Connected-station passive discovery on T2

On 29 November 2026 the QSDK relay's stock supplicant accepted two separate requests for a passive scan on its current frequency. Each request was exactly `SCAN TYPE=ONLY passive=1 freq=6595` on wmbhsta0. Both returned OK and generated SCAN-STARTED and SCAN-RESULTS events.

| UTC start | Associated BSS age before → one second after | Traffic evidence |
| --- | --- | --- |
| 22:15:44 | 16 → 1 s | BusyBox rejected the fractional ping interval. Concurrent traffic was unmeasured. Five independent probes passed afterward. |
| 22:16:56 | 73 → 1 s | All 180 source-bound ICMP probes returned at a 50 ms request interval across nine seconds. Maximum inter-reply gap was 52.38 ms and maximum RTT was 4.208 ms. |

Before the second request, the router's existing t2-probe returned six of six replies in a short validity check. It then started the nine-second series. A separate reply from 10.98.98.1 was verified before issuing the scan. The request was issued at relay uptime 313124.27 seconds. Reply timings are available in the [per-probe receipt](evidence/t2-passive-6595-scan-probes-2026-11-29.csv).

In both checks, the SSID remained wmesh-bh, the BSSID was 02:03:7f:12:dd:df and the station remained authorized on interface index 121 at 6595 MHz. Before and after the measured scan, the supplicant reported COMPLETED on network ID 0 and the source-specific route from 10.98.98.2 to 10.98.98.1 used wmbhsta0. The driver association timer advanced from 312823 to 312832 seconds. No channel or profile changes were issued. This verifies refreshing the connected parent's scan record; detecting a different candidate parent was outside this check. The passive mode is the mode requested from the supplicant; no independent RF capture was taken.
