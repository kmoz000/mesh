# Protected FT-SAE BSS transition on two QSDK BSSes

The unpinned T2 client accepted an AP-initiated 802.11v transition with status 0 and selected the requested BSSID. It then used full SAE authentication at the target. The target attempted four EAPOL M1 transmissions and never authorized the station. The client recovered on the original BSSID. This test recorded neither an over-the-air 802.11r transaction nor client service on the selected target.

Both temporary BSSes ran on a single root radio at 2417 MHz using one hostapd. They required FT-SAE and PMF, shared mobility domain fd6d, and used reciprocal R0KH/R1KH entries, PMK-R1 push and over-the-air FT policy. An independently guarded second T2 supplied the station. The default QSDK nl80211 EAPOL transport was active. The client completed its initial SAE-derived FT association and four-way handshake on A. Both ends confirmed client TCP service before the invitation. Each source carried a verified same-SSID target Neighbor Report, including preference 255. The run used one protected request with zero disassociation timer. No supplicant-forced roam was issued.

| Root uptime (seconds) | Observation |
|---:|---|
| 310584.62 | A authorized the client |
| 310607.65 | cameshd submitted the BTM request, A to B |
| 310607.71 | A disconnected |
| Within 1.01 s of the request | B reported association and MFP, without authorization |
| 310613.19 | A authorized the client again after 5.48 s away |

The shared authenticator recorded two PMK-R1 push events. At B it recorded SAE algorithm 3, reassociation and `ft_tk=0`. It then sent M1 four times, received no M2 and disconnected the station with reason 15. Relay supplicant diagnostics confirmed candidate acceptance and the connect attempt, with no M1 received from B or M2 sent to B in that interval. The packet's over-the-air disposition was unobserved. A completed a new four-way handshake. At 00:03:55 UTC, A had observed 212 source-bound TCP SYNs and 212 replies including baseline traffic; B had zero in either direction.

Root cleanup removed both test BSSes, the private bridge, its prefix and the credential stage. Root ath0 returned to its baseline 2417 MHz/20 MHz readback, the backhaul probe passed, Ethernet carrier was up, the management route remained on eth0 and the boot ID and persistent wireless configuration hash matched baseline.

[Root hardware trace, peer authorization, message counts, traffic by BSSID and cleanup](evidence/t2-protected-btm-root/ft-sae-btm.txt)
