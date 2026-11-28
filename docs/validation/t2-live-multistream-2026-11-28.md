# Live T2 eight-stream throughput — 28 November 2026 UTC

The existing v0.1.0 two-node backhaul was tested without changing its radio
configuration. Root `wmbh0` and relay `wmbhsta0` remained on channel 129,
6595 MHz, **160 MHz** width. The root's QSDK `wifi2.tdma` setting remained
`1 0 5000 10 0 10`; the driver TDMA stats reported zero queue drops before
the test. This test did not compare TDMA modes.

`iperf3` used source-bound `10.98.98.2` and `10.98.98.1`, eight parallel TCP
streams and eight seconds per direction. A temporary root firewall rule
restricted to the relay source and TCP port 5210 permitted each test. It was
removed and verified absent afterward; no iperf server remained.

| Direction | Sender average | Receiver average | Best full second | TCP retransmits |
| --- | ---: | ---: | ---: | ---: |
| Relay → root | 1434 Mbit/s | **1406 Mbit/s** | 1568 Mbit/s | 0 |
| Root → relay | 1639 Mbit/s | **1613 Mbit/s** | 1764 Mbit/s | 0 |

The earlier [one-stream live check](t2-live-rate-check-2026-11-28.md) returned
1084 and 1044 Mbit/s at the receivers over four seconds. These short,
router-to-router tests establish current loaded throughput on this single
160 MHz backhaul; they do not qualify 320 MHz, two-link MLO, client roaming,
multi-hop latency, or sustained external-client throughput. QSDK TDMA was
already enabled and cannot be credited with an improvement without a controlled
baseline and A/B comparison.
