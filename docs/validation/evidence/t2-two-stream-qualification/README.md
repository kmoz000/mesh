# Two-spatial-stream EHT160 client on a physical T2 pair

A dedicated station on a four-chain T2 negotiated **two spatial streams in both directions** with the existing 6595 MHz AP. The highest measured receiver goodputs were **1.916 Gbit/s upload and 1.874 Gbit/s download**, with loaded ICMP p95 of 15.296 and 15.061 ms respectively. None of the measured operating points reached 2.000 Gbit/s with p95 at or below 10 ms. These results apply to the constrained T2, its driver, and this AP. A consumer client with two physical chains remains unmeasured.

| Eight TCP streams, standard MTU | Upload Gbit/s | Upload p95 ms | Download Gbit/s | Download p95 ms |
|---|---:|---:|---:|---:|
| Default receive queues, unpaced | 1.432 | 7.325 | 1.592 | 12.373 |
| Bilateral receive steering, unpaced | 1.916 | 15.296 | 1.874 | 15.061 |
| Bilateral receive steering, paced 265 Mbit/s per stream | 1.899 | 15.088 | 1.835 | 14.641 |

The six eight-second transfers used one continuous association, four parallel iperf3 processes and two streams per process. Upload and download ran separately. The score sums bytes from the actual receiver for each stream and divides by a common interval on the client clock. Its boundaries bracket all four processes, with 10 ms clock resolution. For the reverse direction, the AP acted as sender. Both endpoints independently recorded the requested pacing. Both native scheduler settings stayed at their existing 5000 Mbit/s limit. Guarded receive steering changed only the four software RX queue masks of the associated VAPs from 0 to hexadecimal b (CPUs 0, 1 and 3).

All 487 source-bound ICMP probes sent within the six measured intervals received replies. A separate 1500-byte DF smoke test passed. RTT p95 uses the nearest-rank percentile of the in-window replies. Linux reported zero sender TCP retransmissions across the six windows. There was one window per direction and setting; repeatability and a platform-wide maximum were not estimated.

## How the limit was verified

* An initial protected association with only the station VIF's `nss 2` applied changed the AP's EHT160 RXNSS/TXNSS readback from **4/4 to 4/2**. This failed the bilateral gate before throughput traffic.
* On the disposable VIF, the matched QSDK native `eht_rxmcsmap` and `eht_txmcsmap` commands each take three map words, for up to 80, 160 and 320 MHz. The station's EHT capability builder takes the smaller of each configured four-bit NSS count and the corresponding device capability. We supplied decimal 8738 (0x2222) for all three words in each direction before association. The installed getter and driver log independently returned those values. The participating `umac.ko` image on both routers had SHA256 `f29811c727b310f0cd77c4f00fa2ceedf5da5295ee6c8ad60e0dfe850cdf609e`. See [guard changes](guard.patch).
* On each of two fresh map-qualified associations the AP independently reported EHT160 **RXNSS 2 / TXNSS 2** for the enrolled peer and showed AUTHORIZED and MFP. The private, unbridged, three-address station reported SAE COMPLETED and a private source route. Its per-band maps describe the EHT capability used for this trial; the 6 GHz AP remained on channel 129 at 160 MHz.
* During every matched load window the firmware's exact-MAC `wifistats wifi2 11 --mac <peer>` returned distinct TX and RX NSS and MCS histograms at both endpoints. The cumulative histograms included thousands of two-stream observations and zero counts at NSS 3 through 8. MCS 13 had the highest count in each traffic direction. These are separate cumulative histograms, with no packet-level pairing of MCS and NSS. A station nl80211 event exposed only the AP's association response IEs; a raw copy of the station's association request was unavailable. The capability claim relies on the station's programmed EHT maps and the AP's negotiated peer table.
* The earlier unsteered map-qualified run measured 1.258 Gbit/s upload and 1.536 Gbit/s download. Its BusyBox ping command rejected fractional intervals; its independent p95 is unavailable. The table instead uses the repeated baseline and time-stamped ICMP helper from the matched session.

The station's incumbent mesh service was parked under the existing device-local role rollback guard, with independently authenticated Ethernet management. No AP radio setting was changed. After each run the original SAE association, bidirectional management pings, and stock four-stream readback returned. After the matched run both endpoints confirmed zero RX masks, the relay confirmed automatic EHT maps, and all owned private VIFs, endpoints, scoped rules, stages and watchers were gone.

Run `python3 score.py` in this directory to reproduce [the result](result.json). The [matched capture](matched.tar.gz) contains all 24 paired iperf3 JSON records, timing, ICMP, firmware counts, admission and cleanup receipts. The [first admission](nss-only.tar.gz) and [first bidirectionally limited run](native-map-baseline.tar.gz) are preserved separately.
