# T2 native four-address client forwarding, 29 November 2026

## Isolated fixture and association

Root `.38` held a dedicated WPA3-SAE/PMF 5 GHz Multi-AP backhaul BSS on
5745 MHz/80 MHz with an independent `198.18.88.1/29` test bridge. Relay
`.39` used a separately guarded CSA of its 5 GHz `ath1` from 5580/80 to
5745/80 and created a temporary `csta88` station on phy2. The existing
6 GHz backhaul, Ethernet management, production bridges, network defaults,
and UCI files remained in place. The temporary SAE credential was confined
to a root-owned `0600` tmpfs file and is absent from this report.

Relay's working native profile used Linux/firmware station MAC
`06:03:7f:12:46:46`, exact root BSSID `0e:03:7f:12:41:41`, QSDK
`cfg80211tool csta88 wds 1`, `cfg80211tool_mesh csta88 map 1`, and
`cfg80211tool_mesh csta88 MapBSSType 128`. Readbacks were 1, 1 and 128.
The existing global supplicant had `sae_pwe=0` and stayed scanning; setting
`sae_pwe=1` (H2E only) made the station reach `COMPLETED`/SAE on 5745 MHz.
`iw dev csta88 info` then showed **`4addr: on`**. `sae_pwe=2` was not tried.
Root independently confirmed authenticated/authorized/MFP/WDS station state.

## Negative control: disposable AP name rejected by QSDK

The first root BSS used a disposable `cap…` interface name. Hostapd tried to
create a per-station AP VLAN `cap…sta1`; QSDK rejected it with
`osif_create_wds_ext_netdev_alloc: Invalid AP VLAN number …:-1` and `-EINVAL`.
Relay's station was associated and four-address enabled, but both an
independent client and a direct station address had `198.18.88.1` ARP
`INCOMPLETE`/`FAILED`; no TCP flow passed. A temporary root HMWDS mapping
for the client MAC also failed to repair it. These failures are retained in
[`failure-readback.txt`](evidence/t2-native4-relay-2026-11-29/failure-readback.txt).

Root then used an otherwise free disposable **`ath4`** AP name, matching the
QSDK driver's `ath%d.sta%d` parser. Hostapd successfully created
`ath4.sta1`, placed it in the isolated root bridge, and learned the distinct
downstream client MAC `02:ca:fe:88:00:03` on that port. A relay veth client
namespace used `198.18.88.3/29` behind `cab88`; the station itself and
client were separate MACs. Client ARP resolved root's bridge MAC
`02:af:c9:ff:c7:ba` and all four TCP iperf3 runs completed in both
directions:

| Direction | Streams and duration | Receiver bytes | Receiver Mb/s | Result |
| --- | ---: | ---: | ---: | --- |
| Client → root | 1 × 2 s | 7,626,616 | 30.317 | pass |
| Root → client | 1 × 3 s | 11,404,448 | 30.411 | pass |
| Client → root | 4 × 10 s | 37,992,624 | 29.764 | pass |
| Root → client | 4 × 10 s | 37,411,976 | 29.929 | pass |

The raw receiver JSON and sanitized relay readbacks are in
[`evidence/t2-native4-relay-2026-11-29/`](evidence/t2-native4-relay-2026-11-29/).
Root also reported 4/4 ARP and 5/5 ICMP from its end and captured the
distinct client MAC on `ath4.sta1`. The root's TDMA setting read back a
30 Mbit/s cap; prior A/B/A testing tied that setting to the 30 Mbit/s
plateau. These runs establish native client forwarding, **not** an uncapped
throughput limit or the advertised peak-rate target.

## Restoration and remaining gate

The relay explicitly removed its client namespace, veth pair, bridge and
dedicated station, then restored `ath1` to 5580 MHz/80 MHz. The postcheck
showed `ath1` `ENABLED`, both temporary interfaces absent, `eth0` carrier
`1`, the management path still on `wantastic0`, the 6 GHz path still on
`wmbhsta0`, unchanged boot ID
`ca6c9a17-1b59-4e82-9844-dee69d2c5a70`, and unchanged
`/etc/config/wireless` SHA-256
`23349427fff3536227ff4e4836fab23770efcd35d0fb786c42a1a4e313e4ae56`.
Root separately guarded and restored its AP and isolated bridge.

This qualifies a **virtual downstream client MAC over a native four-address
5 GHz WDS/Multi-AP link** on the T2 pair. It does not qualify physical
client roaming, DHCP from the production LAN, automatic wired failover,
multi-link survival, or uncapped client throughput.
