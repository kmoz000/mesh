# Secure 5 GHz router-as-client TCP throughput

On 29 November 2026 the T2 relay associated as a station on the root's isolated WPA3-SAE BSSID 0e:03:7f:12:41:41. The root read back 5745 MHz primary, 5775 MHz center and 80 MHz width on its temporary unbridged AP. Its hostapd recorded a completed pairwise handshake and authorization with MFP. The active mesh backhaul stayed on its separate 6595 MHz radio.

The isolated service endpoints were 198.18.88.2 on the station and 198.18.88.1 on the AP. Each direction used four TCP streams for ten seconds. The AP received 38,164,936 bytes at 29.777 Mbit/s. The station received 37,299,032 bytes at 29.839 Mbit/s.

Both endpoints' native wifi1 TDMA readers reported an enabled 30 Mbit/s speed limit. On the root this matched its saved wireless configuration. The 2.4 GHz radio also reported 30 Mbit/s and the separate 6 GHz backhaul reported 5000 Mbit/s. The 5 GHz radio had aggregation enabled and ATF commit disabled. Root `wlanconfig` observed 4×4 EHT80, median TX/RX PHY rates of 2402/2402 Mbit/s and −31 dBm RSSI during both directions. The AP's root qdisc was noqueue.

| Dominant AP data direction | Intervals | Median AP interface Mbit/s | Median aggregate CPU busy |
| --- | ---: | ---: | ---: |
| Receiving | 10 | 31.1 | 6.0% |
| Transmitting | 8 | 30.9 | 6.1% |

Intervals were approximately one second. Direction uses successive byte-counter differences when one direction exceeded 12 Mbit/s and was at least four times the opposite direction. CPU busy excludes idle and iowait from the first eight Linux CPU counters. Interface byte rates include traffic overhead. Receiver TCP goodput above comes from iperf3. A T2 router supplied the four-stream radio station. [Root load samples](evidence/t2-5ghz-root-2026-11-29/baseline-ap-load.tsv) and [native TDMA readbacks](evidence/t2-5ghz-root-2026-11-29/baseline-tdma.txt).

## Native speed-limit A/B

While stock 5 GHz APs had no stations, each router armed a local watchdog and changed only its native speed limit from 30 to 5000 Mbit/s. The radio stayed enabled in group-policy 0, with 64 ms slots, zero guard and 1000 slots. The saved UCI tuple remained `1 0 30 64 0 1000`. The vendor debugfs writer signaled failure on the change. A separate read of all six driver fields confirmed `1 0 5000 64 0 1000` and the active peer's native scheduler stats also showed 5000 Mbit/s. [Setter receipt](evidence/t2-5ghz-root-2026-11-29/rate-write.txt) and [active configuration](evidence/t2-5ghz-root-2026-11-29/raised-tdma.txt).

| Receiver result | Original 30 Mbit/s limit | Temporary 5000 Mbit/s limit | Ratio |
| --- | ---: | ---: | ---: |
| Station to root AP | 29.777 Mbit/s | 1354.853 Mbit/s | 45.5× |
| Root AP to station | 29.839 Mbit/s | 1416.884 Mbit/s | 47.5× |

The second run used the same SSID, station address, BSSID, 5745 MHz primary, 80 MHz width, endpoint addresses, SAE/PMF and four TCP streams per direction. Receiver byte counts were 1,696,159,688 toward the AP and 1,771,153,056 toward the station. Median sampled AP TX and RX PHY rates remained 2402 Mbit/s in each direction, with median RSSI −31 dBm. Aggregate root CPU busy rose to 34.7% receiving and 24.1% transmitting. The source-specific route and peer counters identified the disposable AP as the actual data path. This establishes the effect of the configured speed limit on this T2 pair. It measures a four-stream router acting as a station with router-local endpoints. [Raised-limit samples](evidence/t2-5ghz-root-2026-11-29/raised-ap-load.tsv).

The restored root's live tuple and saved configuration both read `1 0 30 64 0 1000`. Its original wireless configuration SHA-256, boot ID and daemon PID remained intact. The temporary AP, test IPv4 address and route were removed, and a source-bound backhaul probe succeeded. [Root restoration](evidence/t2-5ghz-root-2026-11-29/restored-tdma.txt).

## Restored-limit repeat

At the restored 30 Mbit/s setting, the team repeated the same ten-second, four-stream TCP workloads with the same annotated iperf3 build used in the raised-limit run. Its JSON confirms TCP, four streams, the intended direction and no target bitrate. The native station-level driver stats independently showed the active station's 30 Mbit/s limit. Receiver goodput returned to the initial range in both directions.

| Stage | Station to AP Mbit/s | AP to station Mbit/s | Sender retransmits, up / down |
| --- | ---: | ---: | --- |
| Original | 29.777 | 29.839 | Unrecorded |
| Raised | 1354.853 | 1416.884 | 10 / 0 |
| Restored | 29.896 | 29.835 | 144 / 0 |

The restored run delivered 38,160,592 bytes to the AP and 37,294,688 bytes to the station. [Restored-limit AP samples](evidence/t2-5ghz-root-2026-11-29/restored-ap-load.tsv).

The relay's generic iw bitrate report during these tests was 4270.4 Mbit/s. The root's vendor station table reported a median of 2402 Mbit/s, with its own four-stream EHT80 indication. The reported source and measurement layer matter when comparing radio rates with user traffic. The TCP results above are receiver payload measurements.
