# Relay-side MTU qualification of a real 5 GHz T2 client

On 2026-11-30 the root T2 used a private WPA3-SAE client at 5745 MHz/EHT80 to reach an isolated relay AP and namespace server. Both wifi1 TDMA ceilings were raised to the previously qualified 5000 Mbit/s trial value **before association**, and both private VAP receive queues retained RPS mask `d` for the full comparison. The only phase variable was end-to-end private-link MTU: 1500 → 2200 → 1500. Relay stock `ath1` and the production 6 GHz backhaul stayed at MTU 1500.

| Phase | Private MTU | Client → AP receiver goodput | AP → client receiver goodput |
|---|---:|---:|---:|
| A1 | 1500 | 1.672 Gbit/s | 1.628 Gbit/s |
| B | 2200 | 1.607 Gbit/s | 1.473 Gbit/s |
| A2 | 1500 | 1.645 Gbit/s | 1.658 Gbit/s |

These are the root receiver's conservative common-window results from four simultaneous two-stream iperf3 processes, six seconds per direction. The larger MTU did not improve goodput and none of the six measurements reached 2 Gbit/s. It reduced loaded p95 RTT in this short test; the root report retains exact RTT, retransmissions, DF-packet witnesses and denominators at `docs/validation/t2-fronthaul5-mtu-root-2026-11-30.md` (companion commit `cbeff1909e8823816f9f0405b7570d47475c6f01`). One treatment window per direction cannot establish a general latency benefit.

The relay [1 Hz raw peer, CPU and four-link MTU trace](evidence/t2-fronthaul5-mtu-relay-2026-11-30/relay-monitor.txt) observed MTU transitions at relay uptimes 334554.46 (1500→2200) and 334573.66 (2200→1500). The private AP was `capnmgdhppg1`, BSSID `06:03:7f:12:46:46`, and the only peer was the root test station `0e:03:7f:12:41:41`. The private AP and server bridge each advertised max MTU at least 2200. The peer stayed EHT80 with four TX/RX spatial streams and about −32 dBm RSSI. The QSDK station table reported 2402 Mbit/s last PHY in both directions; Linux `iw station get` simultaneously reported 4270.4 Mbit/s. These getters disagree, so neither is used as application goodput. The root's paired QSDK per-MCS counters showed 99.335–99.831% of observed EHT transmissions at MCS 11 across the six windows.

The [identity-bound relay MTU guard](../../tools/t2-fronthaul5-mtu-guard.sh) verified the private AP's PHY, ifindex, MAC, bridge membership and baseline MTU; its local timer restored all four private links to 1500. The prior private server guard and AP owner removed only their owned links and namespace. RPS masks returned to zero, TDMA to the original `1 0 30 64 0 1000`, and the relay's guarded channel switch returned stock `ath1` to 5580/80. [Final relay readback](evidence/t2-fronthaul5-mtu-relay-2026-11-30/final.txt) shows the original boot, production wireless hash, no private AP/bridge/namespace and successful source-bound 6 GHz fallback. The private key and all trial stages were deleted.
