# Direct 5 GHz Wi-Fi client TCP on two T2 routers

The T2 station reached **1.685 Gbit/s sending and 1.654 Gbit/s receiving** across six standard-MTU trials. Binding both endpoints directly to their wireless path and requesting TCP zero-copy did not reach the 2 Gbit/s client goal. The single zero-copy upload was 1.4% above the average of the two ordinary uploads. Download was 0.3% below its ordinary average. One bracket on one pair cannot establish a repeatable performance gain. [Receiver byte counts and RTT samples](evidence/t2-fronthaul5-direct-2026-11-30/results.csv)

| TCP treatment | Client → relay Gbit/s | Relay → client Gbit/s | Loaded p95 RTT up / down |
|---|---:|---:|---:|
| Ordinary A1 | 1.650 | 1.654 | 37.94 / 29.43 ms |
| Zero-copy requested | 1.685 | 1.644 | 35.14 / 35.89 ms |
| Ordinary A2 | 1.672 | 1.644 | 33.59 / 24.95 ms |

The client bound `198.18.88.5/32` directly to its private EHT80 station, `csta5`. A single owned host route reached the relay's `198.18.88.2/32` on the private AP bridge. Each observed TCP socket reported those endpoints. The station associated over WPA3-SAE at 5745 MHz, center 5775 MHz. During the six windows its RX and TX counters each increased by over 4 GB. Traffic on the root's Ethernet and existing backhaul increased by under 0.2 MB per interface. The relay's endpoint terminated on the bridge. Its idle veth kept the same RX byte count while the relay bridge counters advanced by gigabytes. [Relay counters and endpoint checks](t2-direct-5ghz-client-2026-11-30.md) [Station association and source route](evidence/t2-fronthaul5-direct-2026-11-30/admission) · [TCP JSON, actual runner and interface counter snapshots](evidence/t2-fronthaul5-direct-2026-11-30/raw.tgz)

All tests kept MTU 1500, TCP MSS 1448, four iperf3 3.10.1 processes with two streams each, and bilateral private RX queue masks `d`. Each radio's native TDMA limit was set to 5,000 Mbps before peer admission under local rollback. The endpoint clocks bracket all concurrent processes in each six-second directional run. Goodput divides the four receivers' combined bytes by that common interval. Source-bound 100 ms ICMP probes returned 61/61 replies per interval, and iperf3 reported zero sender retransmissions in all six. Only B passed `-Z` to the client for the two transfers. The JSON does not record sender syscalls. [Root native limit](evidence/t2-fronthaul5-direct-2026-11-30/root-tdma) · [Relay native limit](evidence/t2-fronthaul5-direct-2026-11-30/relay-tdma)

Both 5 GHz PHY inventories advertise TX/RX 4096-QAM and four-stream MCS 0–13 at up to 80 MHz. Both QSDK high-MCS getters returned enabled. Across the first to last mid-run station snapshots, QSDK counted 2,977,876 of 2,977,884 TX EHT observations and 3,016,435 of 3,036,990 RX EHT observations at MCS 11. It counted eight TX and 268 RX observations at MCS 12, and zero TX and 6,506 RX observations at MCS 13. The six last-rate snapshots showed 2,402 Mbps in both directions. The association request's EHT capability map was not captured. [Root PHY capabilities](evidence/t2-fronthaul5-direct-2026-11-30/root-radio-capabilities) · [Relay PHY capabilities](evidence/t2-fronthaul5-direct-2026-11-30/relay-radio-capabilities)

Both routers' 5 GHz drivers returned nl80211 feature flags `0x020482a5`, including per-interface TX power control (bit `0x200`). The native power-policy getter was unsupported and neither radio had a persistent power value set. In a previous private AP trial, both a 15 dBm limit and a 15 dBm fixed setting received acknowledgments. The AP and stock interface continued to report 28 dBm and peer signal stayed at −32 dBm. After that trial the stock interface initially reported 28 dBm on its original channel, compared with 23 dBm before. This leaves the private treatment and its exact rollback unverified. The direct throughput campaign made no TX-power changes. [Root feature flags](evidence/t2-fronthaul5-direct-2026-11-30/root-vif-txpower) · [Relay feature flags](evidence/t2-fronthaul5-direct-2026-11-30/relay-vif-txpower) · [Earlier power commands and radio readbacks](evidence/t2-ai-real-5g-client-2026-11-30/power-attempts.txt)

Both nodes retained their boot IDs and production wireless settings. The client interface and trial routes were removed, the private AP and listeners stopped, RX queues returned to their original masks, and both radios returned to the original 30 Mbps TDMA setting. Root remained at 5745/80 and relay returned to 5580/80. The independent 6 GHz management path remained reachable. [Root restoration](evidence/t2-fronthaul5-direct-2026-11-30/root-restored) · [Relay restoration](evidence/t2-fronthaul5-direct-2026-11-30/relay-final)

Recompute the receiver totals from the repository root.

```sh
d=docs/validation/evidence/t2-fronthaul5-direct-2026-11-30
out=$(mktemp -d)
tar xzf "$d/raw.tgz" -C "$out"
python3 "$d/score.py" "$out" | diff - "$d/results.csv"
```
