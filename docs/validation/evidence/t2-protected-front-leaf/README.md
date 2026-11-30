# Two protected 5 GHz fronts and a failed leaf join on T2

On 2026-11-30 the two T2 routers ran a bounded four-role fixture on QSDK Linux 5.4.213. Both upstream stations associated, acquired separate authorized WDS ports, and forwarded traffic sourced behind their respective bridges. Two distinct 5 GHz front APs on .38 then reached AP-ENABLED concurrently. They shared the radio with the active 5 GHz upstream station and operated on channel 149 at 80 MHz.

| Branch | .38 front BSSID | .38 bridge and upstream | .39 upstream AP | Source-bound upstream probes |
|---|---|---|---|---|
| A | 12:03:7f:12:41:41 | br-a24w, cawds24, 2417 MHz | ath5, 06:03:7f:12:83:83 | 2/2 |
| B | 16:03:7f:12:41:41 | br-b24w, cawds25, 5745 MHz | ath4, 06:03:7f:12:46:46 | 2/2 |

The AP-rendering fixture required SAE, protected management frames, an exact operating channel, and positive QSDK WDS/Multi-AP readback for each front before admitting the leaf. On .39 the third station cawds26 acquired four-address mode with an acknowledged explicit SET_INTERFACE and verified readback. Its station MAC and behind-bridge endpoint MAC were distinct. The coordinator reached the A join after the independent upstream reverse verifier accepted both paths. This version printed its reverse-probe output only after a full leaf pass, so that output was unavailable for archival.

During the A attempt .39 sent protected-station disassociation, brought down its stock ath1 and private 5 GHz AP, and disabled its active WDS port for branch B. The driver then reported an attempted connection to A at −26 dBm followed by connection failure. On .38 the five-GHz station lost its selected BSSID and both dependent front APs went down. Kernel timestamps are relative to the respective router's boot. Both new AP logs also recorded an EAPOL packet-socket warning. The logs establish the sequence of disconnection and failed service. They do not resolve the internal firmware policy responsible for it.

The leaf never passed the first source-bound service check. B was never attempted, and end-to-end leaf throughput, roaming latency and automatic parent handoff remain unmeasured on this layout. The independent 6 GHz path delivered 122/122 ICMP replies during the trial. Both wireless configuration digests matched before and after. Both production 5 GHz APs returned to ENABLED with zero clients, and both hostapd and firmware station lists confirmed vacancy. The relay returned to channel 11 and DFS channel 116, finished CAC, and remained on its original 6 GHz backhaul. The operator removed all four test stages.

The .38 fixture source was dcea78b1. The .39 leaf timer updates through 23e3c38d were applied before starting the trial. Staging digests, selected driver and hostapd lines, management probes and restoration readbacks accompany this result. The private AP/leaf fixture and manual A/B trigger do not run the normal parent selection algorithm.
