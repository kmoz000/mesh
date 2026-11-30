# Direction-specific pacing on the live T2 backhaul

This separate calibration used the same four processes, two TCP streams per process, timed software RX queue mask b at both endpoints, independent Ethernet witness and common-clock receiver byte accounting as the previous A/B/A. Each transfer ran for eight seconds with 60 concurrent source-bound ping requests. All seven windows are shown.

| Sender | Mbit/s per stream | Receiver Gbit/s | RTT p95 ms | Ping replies | TCP retransmits |
| --- | ---: | ---: | ---: | ---: | ---: |
| Root | 265 | 2.0992 | 10.606 | 60/60 | 0 |
| Root | 260 | 2.0750 | 7.105 | 60/60 | 0 |
| Root | 260 | 2.0724 | 7.494 | 60/60 | 1 |
| Relay | 260 | 2.0719 | 8.314 | 60/60 | 0 |
| Relay | 260 | 2.0725 | 7.915 | 60/60 | 0 |
| Relay | 262.5 | 2.0924 | 6.525 | 60/60 | 0 |
| Relay | 262.5 | 2.0922 | 7.941 | 60/60 | 0 |

The highest offers observed passing twice at the 10 ms p95 and zero observed ping-loss thresholds were **2.08 Gbit/s root→relay** and **2.10 Gbit/s relay→root**. Root 265 Mbit/s per stream had passed once in the preceding campaign and missed the replicate. Relay 265 Mbit/s had also exceeded 10 ms previously. Rates between these tested steps remain unmeasured. The separate common 255 Mbit/s per-stream setting passed two independent runs in each direction in the preceding campaign. These results describe sender pacing on this pair at the measured operating point.

Both local guards restored the original four zero RX masks on each wireless interface. The existing channel and TDMA tuple remained in force, all 81 numbered Ethernet checks returned, and the temporary listeners, firewall exception and guard stages were removed. The root service remained deployed and the relay continued running its stock agent.
